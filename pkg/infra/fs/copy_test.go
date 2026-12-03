package fs

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCopyFile(t *testing.T) {
	src, err := os.CreateTemp(t.TempDir(), "")
	require.NoError(t, err)
	t.Cleanup(func() {
		err := os.RemoveAll(src.Name())
		assert.NoError(t, err)
	})
	err = os.WriteFile(src.Name(), []byte("Contents"), 0o600)
	require.NoError(t, err)

	dst, err := os.CreateTemp(t.TempDir(), "")
	require.NoError(t, err)
	t.Cleanup(func() {
		err := os.RemoveAll(dst.Name())
		assert.NoError(t, err)
	})

	err = CopyFile(src.Name(), dst.Name())
	require.NoError(t, err)
}

func TestCopyFile_SameFile(t *testing.T) {
	t.Chdir(t.TempDir())

	testCases := []struct {
		name string
		link func(string, string) error
	}{
		{name: "same path"},
		{name: "hard link", link: os.Link},
		{name: "symbolic link", link: os.Symlink},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			const contents = "Contents"
			const perms = os.FileMode(0o600)
			src := filepath.Join(t.TempDir(), "source.txt")
			require.NoError(t, os.WriteFile(src, []byte(contents), perms))
			srcInfo, err := os.Stat(src)
			require.NoError(t, err)

			dst := src
			if tc.link != nil {
				dst = filepath.Join(t.TempDir(), "destination.txt")
				err := tc.link(src, dst)
				if err != nil && runtime.GOOS == "windows" {
					t.Skipf("Cannot create file links on Windows: %v", err)
				}
				require.NoError(t, err)
			}

			require.NoError(t, CopyFile(src, dst))
			require.NoError(t, CopyFile(dst, src))

			data, err := os.ReadFile(filepath.Clean(dst))
			require.NoError(t, err)
			assert.Equal(t, contents, string(data))

			fi, err := os.Stat(dst)
			require.NoError(t, err)
			assert.Equal(t, srcInfo.Mode().Perm(), fi.Mode().Perm())
		})
	}
}

func TestCopyFile_Permissions(t *testing.T) {
	const perms = os.FileMode(0o700)

	src, err := os.CreateTemp(t.TempDir(), "")
	require.NoError(t, err)
	t.Cleanup(func() {
		err := os.RemoveAll(src.Name())
		assert.NoError(t, err)
	})
	err = os.WriteFile(src.Name(), []byte("Contents"), 0o600)
	require.NoError(t, err)
	err = os.Chmod(src.Name(), perms)
	require.NoError(t, err)

	dst, err := os.CreateTemp(t.TempDir(), "")
	require.NoError(t, err)
	t.Cleanup(func() {
		err := os.RemoveAll(dst.Name())
		assert.NoError(t, err)
	})

	err = CopyFile(src.Name(), dst.Name())
	require.NoError(t, err)

	fi, err := os.Stat(dst.Name())
	require.NoError(t, err)

	assert.Equal(t, perms, fi.Mode()&os.ModePerm)
}

// Test case where destination directory doesn't exist.
func TestCopyFile_NonExistentDestDir(t *testing.T) {
	// nolint:gosec
	src, err := os.CreateTemp(t.TempDir(), "")
	require.NoError(t, err)
	t.Cleanup(func() {
		err := os.RemoveAll(src.Name())
		assert.NoError(t, err)
	})

	err = CopyFile(src.Name(), "non-existent/dest")
	require.EqualError(t, err, "destination directory doesn't exist: \"non-existent\"")
}

func TestCopyRecursive_NonExistentDest(t *testing.T) {
	src := t.TempDir()

	err := os.MkdirAll(filepath.Join(src, "data"), 0o750)
	require.NoError(t, err)
	// nolint:gosec
	err = os.WriteFile(filepath.Join(src, "data", "file.txt"), []byte("Test"), 0o644)
	require.NoError(t, err)

	dstParent := t.TempDir()

	dst := filepath.Join(dstParent, "dest")

	err = CopyRecursive(src, dst)
	require.NoError(t, err)

	compareDirs(t, src, dst)
}

func TestCopyRecursive_ExistentDest(t *testing.T) {
	src := t.TempDir()

	err := os.MkdirAll(filepath.Join(src, "data"), 0o750)
	require.NoError(t, err)
	// nolint:gosec
	err = os.WriteFile(filepath.Join(src, "data", "file.txt"), []byte("Test"), 0o644)
	require.NoError(t, err)

	dst := t.TempDir()

	err = CopyRecursive(src, dst)
	require.NoError(t, err)

	compareDirs(t, src, dst)
}

func compareDirs(t *testing.T, src, dst string) {
	sfi, err := os.Stat(src)
	require.NoError(t, err)
	dfi, err := os.Stat(dst)
	require.NoError(t, err)

	require.Equal(t, sfi.Mode(), dfi.Mode())

	err = filepath.Walk(src, func(srcPath string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		relPath := strings.TrimPrefix(srcPath, src)
		dstPath := filepath.Join(dst, relPath)
		sfi, err := os.Stat(srcPath)
		require.NoError(t, err)

		dfi, err := os.Stat(dstPath)
		require.NoError(t, err)
		require.Equal(t, sfi.Mode(), dfi.Mode())

		if sfi.IsDir() {
			return nil
		}

		// nolint:gosec
		srcData, err := os.ReadFile(srcPath)
		require.NoError(t, err)
		// nolint:gosec
		dstData, err := os.ReadFile(dstPath)
		require.NoError(t, err)

		require.Equal(t, srcData, dstData)

		return nil
	})
	require.NoError(t, err)
}
