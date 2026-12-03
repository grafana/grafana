package setting

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// EmbeddedHomeFS holds conf/defaults.ini and the static root files when they
// are compiled into the binary (the embedfs build tag). It is nil otherwise.
var EmbeddedHomeFS fs.FS

func (cfg *Cfg) homeFS() fs.FS {
	if cfg.HomeFS != nil {
		return cfg.HomeFS
	}
	return os.DirFS(cfg.HomePath)
}

// StaticRootFS returns the files under the static root. fromHomeFS reports
// whether they come from HomeFS rather than from StaticRootPath on disk.
func (cfg *Cfg) StaticRootFS() (fsys fs.FS, fromHomeFS bool) {
	if cfg.staticRootFS != nil {
		return cfg.staticRootFS, true
	}
	return os.DirFS(cfg.StaticRootPath), false
}

func (cfg *Cfg) setStaticRootFS(staticRoot string) error {
	cfg.staticRootFS = nil
	if cfg.HomeFS == nil || filepath.IsAbs(staticRoot) {
		return nil
	}

	dir := filepath.ToSlash(filepath.Clean(staticRoot))
	if !fs.ValidPath(dir) {
		return nil
	}

	sub, err := fs.Sub(cfg.HomeFS, dir)
	if err != nil {
		return err
	}
	cfg.staticRootFS = sub
	return nil
}

// ensureTempDir points TMPDIR at the data directory when the system temp
// directory is missing, as it is in a scratch container. Plugin processes
// don't inherit TMPDIR, so it also sets PLUGIN_UNIX_SOCKET_DIR for them.
func (cfg *Cfg) ensureTempDir() {
	if _, err := os.Stat(os.TempDir()); !errors.Is(err, fs.ErrNotExist) {
		return
	}

	dir := filepath.Join(cfg.DataPath, "tmp")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		cfg.Logger.Error("Failed to create temp directory", "path", dir, "error", err)
		return
	}
	if err := os.Setenv("TMPDIR", dir); err != nil {
		cfg.Logger.Error("Failed to set TMPDIR", "path", dir, "error", err)
		return
	}
	if _, ok := os.LookupEnv("PLUGIN_UNIX_SOCKET_DIR"); !ok {
		if err := os.Setenv("PLUGIN_UNIX_SOCKET_DIR", dir); err != nil {
			cfg.Logger.Error("Failed to set PLUGIN_UNIX_SOCKET_DIR", "path", dir, "error", err)
		}
	}
	cfg.Logger.Info("System temp directory is missing, using one in the data directory", "path", dir)
}
