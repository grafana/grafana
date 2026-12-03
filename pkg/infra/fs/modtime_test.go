package fs

import (
	"io"
	iofs "io/fs"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWithModTime(t *testing.T) {
	modTime := time.Date(2026, 12, 2, 16, 0, 0, 0, time.UTC)
	fsys := WithModTime(fstest.MapFS{
		"robots.txt":      {Data: []byte("User-agent: *")},
		"img/grafana.svg": {Data: []byte("<svg/>")},
	}, modTime)

	require.NoError(t, fstest.TestFS(fsys, "robots.txt", "img/grafana.svg"))

	info, err := iofs.Stat(fsys, "img/grafana.svg")
	require.NoError(t, err)
	require.Equal(t, modTime, info.ModTime())

	entries, err := iofs.ReadDir(fsys, "img")
	require.NoError(t, err)
	require.Len(t, entries, 1)
	info, err = entries[0].Info()
	require.NoError(t, err)
	require.Equal(t, modTime, info.ModTime())

	f, err := fsys.Open("robots.txt")
	require.NoError(t, err)
	seeker, ok := f.(io.Seeker)
	require.True(t, ok, "files must stay seekable for http.ServeContent")
	_, err = seeker.Seek(5, io.SeekStart)
	require.NoError(t, err)
	rest, err := io.ReadAll(f)
	require.NoError(t, err)
	require.Equal(t, "agent: *", string(rest))
	require.NoError(t, f.Close())
}
