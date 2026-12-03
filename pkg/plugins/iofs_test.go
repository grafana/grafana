package plugins

import (
	"io"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
)

func TestIOFS(t *testing.T) {
	base := filepath.Join("static", "app", "plugins", "panel", "text")
	pfs := NewIOFS(base, fstest.MapFS{
		"plugin.json":   {Data: []byte(`{"id":"text"}`)},
		"img/icn.svg":   {Data: []byte("<svg/>")},
		"img/empty/.gk": {Data: []byte("")},
	})

	require.Equal(t, FSTypeLocal, pfs.Type())
	require.Equal(t, base, pfs.Base())

	files, err := pfs.Files()
	require.NoError(t, err)
	require.ElementsMatch(t, []string{
		"plugin.json",
		filepath.Join("img", "icn.svg"),
		filepath.Join("img", "empty", ".gk"),
	}, files)

	f, err := pfs.Open(filepath.Join("img", "icn.svg"))
	require.NoError(t, err)
	data, err := io.ReadAll(f)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	require.Equal(t, "<svg/>", string(data))

	_, err = pfs.Open(filepath.Join("..", "secret.txt"))
	require.ErrorIs(t, err, ErrFileNotExist)

	_, err = pfs.Open("img")
	require.ErrorIs(t, err, ErrFileNotExist)

	rel, err := pfs.Rel(filepath.Join(base, "img", "icn.svg"))
	require.NoError(t, err)
	require.Equal(t, filepath.Join("img", "icn.svg"), rel)
}
