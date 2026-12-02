package fs

import (
	"errors"
	"io"
	iofs "io/fs"
	"time"
)

// WithModTime returns fsys with every file and directory reporting modTime,
// for file systems such as embed.FS whose entries have no modification time.
func WithModTime(fsys iofs.FS, modTime time.Time) iofs.FS {
	return modTimeFS{fsys: fsys, modTime: modTime}
}

type modTimeFS struct {
	fsys    iofs.FS
	modTime time.Time
}

func (m modTimeFS) Open(name string) (iofs.File, error) {
	f, err := m.fsys.Open(name)
	if err != nil {
		return nil, err
	}
	return &modTimeFile{File: f, modTime: m.modTime}, nil
}

type modTimeFile struct {
	iofs.File
	modTime time.Time
}

func (f *modTimeFile) Stat() (iofs.FileInfo, error) {
	info, err := f.File.Stat()
	if err != nil {
		return nil, err
	}
	return modTimeInfo{FileInfo: info, modTime: f.modTime}, nil
}

func (f *modTimeFile) Seek(offset int64, whence int) (int64, error) {
	s, ok := f.File.(io.Seeker)
	if !ok {
		return 0, errors.ErrUnsupported
	}
	return s.Seek(offset, whence)
}

func (f *modTimeFile) ReadAt(p []byte, off int64) (int, error) {
	r, ok := f.File.(io.ReaderAt)
	if !ok {
		return 0, errors.ErrUnsupported
	}
	return r.ReadAt(p, off)
}

func (f *modTimeFile) ReadDir(n int) ([]iofs.DirEntry, error) {
	d, ok := f.File.(iofs.ReadDirFile)
	if !ok {
		return nil, &iofs.PathError{Op: "readdir", Err: errors.ErrUnsupported}
	}
	entries, err := d.ReadDir(n)
	for i, e := range entries {
		entries[i] = modTimeEntry{DirEntry: e, modTime: f.modTime}
	}
	return entries, err
}

type modTimeInfo struct {
	iofs.FileInfo
	modTime time.Time
}

func (i modTimeInfo) ModTime() time.Time {
	return i.modTime
}

type modTimeEntry struct {
	iofs.DirEntry
	modTime time.Time
}

func (e modTimeEntry) Info() (iofs.FileInfo, error) {
	info, err := e.DirEntry.Info()
	if err != nil {
		return nil, err
	}
	return modTimeInfo{FileInfo: info, modTime: e.modTime}, nil
}
