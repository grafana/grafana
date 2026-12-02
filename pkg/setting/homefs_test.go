package setting

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func homeFSFixture(t *testing.T) fstest.MapFS {
	t.Helper()

	defaults, err := os.ReadFile("../../conf/defaults.ini")
	require.NoError(t, err)

	return fstest.MapFS{
		"conf/defaults.ini":   {Data: []byte(strings.Replace(string(defaults), "http_port = 3000", "http_port = 4321", 1))},
		"public/build/app.js": {Data: []byte("console.log('embedded')")},
	}
}

func TestLoadingSettingsFromHomeFS(t *testing.T) {
	t.Run("defaults.ini is read from HomeFS instead of HomePath", func(t *testing.T) {
		cfg := NewCfg()
		cfg.HomeFS = homeFSFixture(t)

		err := cfg.Load(CommandLineArgs{HomePath: t.TempDir()})
		require.NoError(t, err)

		assert.Equal(t, "4321", cfg.HTTPPort)
	})

	t.Run("a relative static root path is read from HomeFS", func(t *testing.T) {
		home := t.TempDir()
		cfg := NewCfg()
		cfg.HomeFS = homeFSFixture(t)

		err := cfg.Load(CommandLineArgs{HomePath: home})
		require.NoError(t, err)

		assert.Equal(t, filepath.Join(home, "public"), cfg.StaticRootPath)

		fsys, fromHomeFS := cfg.StaticRootFS()
		assert.True(t, fromHomeFS)
		data, err := fs.ReadFile(fsys, "build/app.js")
		require.NoError(t, err)
		assert.Equal(t, "console.log('embedded')", string(data))
	})

	t.Run("an absolute static root path is read from disk", func(t *testing.T) {
		staticRoot := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(staticRoot, "robots.txt"), []byte("on disk"), 0o600))

		cfg := NewCfg()
		cfg.HomeFS = homeFSFixture(t)

		err := cfg.Load(CommandLineArgs{
			HomePath: t.TempDir(),
			Args:     []string{"cfg:server.static_root_path=" + staticRoot},
		})
		require.NoError(t, err)

		fsys, fromHomeFS := cfg.StaticRootFS()
		assert.False(t, fromHomeFS)
		data, err := fs.ReadFile(fsys, "robots.txt")
		require.NoError(t, err)
		assert.Equal(t, "on disk", string(data))
	})
}

func TestLoadingSettingsWithoutTempDir(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("PLUGIN_UNIX_SOCKET_DIR", "")
	require.NoError(t, os.Unsetenv("PLUGIN_UNIX_SOCKET_DIR"))

	cfg := NewCfg()
	cfg.HomeFS = homeFSFixture(t)
	err := cfg.Load(CommandLineArgs{HomePath: t.TempDir()})
	require.NoError(t, err)

	tmp := filepath.Join(cfg.DataPath, "tmp")
	assert.Equal(t, tmp, os.Getenv("TMPDIR"))
	assert.DirExists(t, tmp)
	assert.Equal(t, tmp, os.Getenv("PLUGIN_UNIX_SOCKET_DIR"))
}

func TestStaticRootFS(t *testing.T) {
	t.Run("without HomeFS, files are read from StaticRootPath", func(t *testing.T) {
		staticRoot := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(staticRoot, "robots.txt"), []byte("on disk"), 0o600))

		cfg := &Cfg{StaticRootPath: staticRoot}

		fsys, fromHomeFS := cfg.StaticRootFS()
		assert.False(t, fromHomeFS)
		data, err := fs.ReadFile(fsys, "robots.txt")
		require.NoError(t, err)
		assert.Equal(t, "on disk", string(data))
	})
}
