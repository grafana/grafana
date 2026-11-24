package webassets

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const remoteManifestJSON = `{
  "entry": { "file": "remoteEntry.1a2b3c.js", "integrity": "sha384-entry" },
  "preload": [
    { "file": "remoteEntry.1a2b3c.js", "integrity": "sha384-entry" },
    { "file": "init.4d5e6f.js", "integrity": "sha384-init" },
    { "file": "chunks/locales.7a8b9c.js" }
  ]
}`

func TestReadRemoteManifest(t *testing.T) {
	t.Run("resolves files against the remote directory and lists the entry once, first", func(t *testing.T) {
		remote, err := readRemoteManifest(strings.NewReader(remoteManifestJSON), BuildDir)
		require.NoError(t, err)

		require.Equal(t, "public/build/enterprise/remoteEntry.1a2b3c.js", remote.Entry.FilePath)
		require.Equal(t, "sha384-entry", remote.Entry.Integrity)

		paths := make([]string, 0, len(remote.Preload))
		for _, f := range remote.Preload {
			paths = append(paths, f.FilePath)
		}
		require.Equal(t, []string{
			"public/build/enterprise/remoteEntry.1a2b3c.js",
			"public/build/enterprise/init.4d5e6f.js",
			"public/build/enterprise/chunks/locales.7a8b9c.js",
		}, paths)
	})

	t.Run("preloads the entry when the manifest lists nothing else", func(t *testing.T) {
		remote, err := readRemoteManifest(strings.NewReader(`{"entry":{"file":"remoteEntry.js"}}`), BuildDir)
		require.NoError(t, err)
		require.Len(t, remote.Preload, 1)
		require.Equal(t, remote.Entry, remote.Preload[0])
	})

	t.Run("rejects files that could load code from outside the remote directory", func(t *testing.T) {
		for name, file := range map[string]string{
			"empty":              "",
			"absolute url":       "https://evil.example/remoteEntry.js",
			"protocol relative":  "//evil.example/remoteEntry.js",
			"absolute path":      "/public/build/app.js",
			"parent directory":   "../app.js",
			"nested parent":      "chunks/../../app.js",
			"unclean path":       "chunks//a.js",
			"query":              "remoteEntry.js?x=1",
			"fragment":           "remoteEntry.js#x",
			"backslash":          `chunks\a.js`,
			"not a script":       "remoteEntry.json",
			"data url":           "data:text/javascript,alert(1)",
			"scheme without ext": "javascript:alert(1).js",
		} {
			t.Run(name, func(t *testing.T) {
				_, err := readRemoteManifest(strings.NewReader(`{"entry":{"file":"`+strings.ReplaceAll(file, `\`, `\\`)+`"}}`), BuildDir)
				require.Error(t, err)
			})
		}
	})

	t.Run("rejects an invalid preload file", func(t *testing.T) {
		_, err := readRemoteManifest(strings.NewReader(`{"entry":{"file":"a.js"},"preload":[{"file":"../b.js"}]}`), BuildDir)
		require.ErrorContains(t, err, "preload")
	})

	t.Run("rejects invalid json", func(t *testing.T) {
		_, err := readRemoteManifest(strings.NewReader(`{`), BuildDir)
		require.Error(t, err)
	})
}

// writeBuild creates a build directory with the assets manifest of testdata and, optionally, a remote.
func writeBuild(t *testing.T, remoteManifest string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), BuildDir)
	require.NoError(t, os.MkdirAll(dir, 0o750))

	assets, err := os.ReadFile("testdata/assets-manifest.json")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, AssetsManifestFile), assets, 0o600))

	if remoteManifest != "" {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, RemoteDir), 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(dir, RemoteDir, RemoteManifestFile), []byte(remoteManifest), 0o600))
	}
	return filepath.Join(dir, AssetsManifestFile)
}

func TestReadWebAssetsFromFileRemote(t *testing.T) {
	t.Run("has no remote when the build has none", func(t *testing.T) {
		assets, err := ReadWebAssetsFromFile(writeBuild(t, ""))
		require.NoError(t, err)
		require.Nil(t, assets.Remote)
	})

	t.Run("reads the remote beside the assets manifest and prefixes it with the CDN", func(t *testing.T) {
		assets, err := ReadWebAssetsFromFile(writeBuild(t, remoteManifestJSON))
		require.NoError(t, err)
		require.NotNil(t, assets.Remote)

		assets.SetContentDeliveryURL("https://cdn.example/grafana/1.2.3/")
		require.Equal(t, "https://cdn.example/grafana/1.2.3/public/build/enterprise/remoteEntry.1a2b3c.js", assets.Remote.Entry.FilePath)
		for _, f := range assets.Remote.Preload {
			require.True(t, strings.HasPrefix(f.FilePath, "https://cdn.example/grafana/1.2.3/public/build/enterprise/"), f.FilePath)
		}
	})

	t.Run("ignores a broken remote manifest and keeps the page working", func(t *testing.T) {
		assets, err := ReadWebAssetsFromFile(writeBuild(t, `{"entry":{"file":"../app.js"}}`))
		require.NoError(t, err)
		require.Nil(t, assets.Remote)
		require.NotEmpty(t, assets.JSFiles)
	})
}

func TestReadWebAssetsFromCDNRemote(t *testing.T) {
	assetsManifest, err := os.ReadFile("testdata/assets-manifest.json")
	require.NoError(t, err)

	serve := func(remoteStatus int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/public/build/assets-manifest.json":
				_, _ = w.Write(assetsManifest)
			case "/public/build/enterprise/remote-manifest.json":
				if remoteStatus != http.StatusOK {
					w.WriteHeader(remoteStatus)
					return
				}
				_, _ = w.Write([]byte(remoteManifestJSON))
			default:
				http.NotFound(w, r)
			}
		}))
	}

	t.Run("reads the remote from the same base URL as the assets manifest", func(t *testing.T) {
		srv := serve(http.StatusOK)
		defer srv.Close()

		assets, err := ReadWebAssetsFromCDN(context.Background(), BuildDir, srv.URL+"/")
		require.NoError(t, err)
		require.NotNil(t, assets.Remote)
		require.Equal(t, srv.URL+"/public/build/enterprise/remoteEntry.1a2b3c.js", assets.Remote.Entry.FilePath)
	})

	t.Run("treats a missing remote manifest as no remote", func(t *testing.T) {
		srv := serve(http.StatusNotFound)
		defer srv.Close()

		assets, err := ReadWebAssetsFromCDN(context.Background(), BuildDir, srv.URL+"/")
		require.NoError(t, err)
		require.Nil(t, assets.Remote)
	})

	t.Run("does not fail the page when the remote manifest cannot be served", func(t *testing.T) {
		srv := serve(http.StatusInternalServerError)
		defer srv.Close()

		assets, err := ReadWebAssetsFromCDN(context.Background(), BuildDir, srv.URL+"/")
		require.NoError(t, err)
		require.Nil(t, assets.Remote)
		require.NotEmpty(t, assets.JSFiles)
	})
}
