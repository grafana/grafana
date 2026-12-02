package rendering

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
)

// imagePath returns a path on disk for public/img/<name>.
func (rs *RenderingService) imagePath(name string) (string, error) {
	staticRoot, fromHomeFS := rs.Cfg.StaticRootFS()
	if !fromHomeFS {
		return filepath.Join(rs.Cfg.HomePath, "public", "img", name), nil
	}
	return extractStaticImage(staticRoot, rs.Cfg.DataPath, name)
}

// extractStaticImage copies img/<name> from staticRoot into dataPath, because
// callers read RenderResult.FilePath from disk.
func extractStaticImage(staticRoot fs.FS, dataPath, name string) (string, error) {
	if name != filepath.Base(name) {
		return "", fs.ErrNotExist
	}
	data, err := fs.ReadFile(staticRoot, path.Join("img", name))
	if err != nil {
		return "", err
	}

	dir := filepath.Join(dataPath, "embedded", "img")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, name+".*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}

	dest := filepath.Join(dir, name)
	if err := os.Rename(tmp.Name(), dest); err != nil {
		return "", err
	}
	return dest, nil
}
