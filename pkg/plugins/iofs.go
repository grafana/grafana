package plugins

import (
	"io/fs"
	"path/filepath"
)

var _ FS = IOFS{}

// IOFS is a read-only plugins.FS backed by an fs.FS, such as an embed.FS.
type IOFS struct {
	fsys     fs.FS
	basePath string
}

// NewIOFS returns an IOFS that reads files from fsys. basePath is the path
// reported by Base(), and uses os-specific path separators.
func NewIOFS(basePath string, fsys fs.FS) IOFS {
	return IOFS{fsys: fsys, basePath: basePath}
}

func (f IOFS) Type() FSType {
	return FSTypeLocal
}

func (f IOFS) Base() string {
	return f.basePath
}

func (f IOFS) Rel(p string) (string, error) {
	return filepath.Rel(f.basePath, p)
}

// Open opens the named file. The name uses os-specific path separators.
// Directories and missing files return ErrFileNotExist.
func (f IOFS) Open(name string) (fs.File, error) {
	cleanPath, err := CleanRelativePath(name)
	if err != nil {
		return nil, err
	}

	file, err := f.fsys.Open(filepath.ToSlash(cleanPath))
	if err != nil {
		return nil, ErrFileNotExist
	}

	info, err := file.Stat()
	if err != nil || info.IsDir() {
		_ = file.Close()
		return nil, ErrFileNotExist
	}
	return file, nil
}

// Files returns the paths of all files in the FS, using os-specific path
// separators.
func (f IOFS) Files() ([]string, error) {
	var files []string
	err := fs.WalkDir(f.fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			files = append(files, filepath.FromSlash(p))
		}
		return nil
	})
	return files, err
}
