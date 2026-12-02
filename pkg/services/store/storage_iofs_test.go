package store

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/filestorage"
)

func TestIOFSStorage(t *testing.T) {
	s := newIOFSStorage(t.Context(), RootStorageMeta{ReadOnly: true, Builtin: true}, RootStorageConfig{
		Prefix: RootPublicStatic,
		Name:   "Public static files",
		Disk: &StorageLocalDiskConfig{
			Roots: []string{"/img/", "/testdata/"},
		},
	}, fstest.MapFS{
		"img/icons/Grafana.svg": {Data: []byte("<svg/>")},
		"img/bg/p1.png":         {Data: []byte("png")},
		"build/app.js":          {Data: []byte("js")},
	})
	require.True(t, s.Meta().Ready)

	f, ok, err := s.Store().Get(t.Context(), "/img/icons/Grafana.svg", &filestorage.GetFileOptions{WithContents: true})
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "<svg/>", string(f.Contents))
	require.Equal(t, "/img/icons/Grafana.svg", f.FullPath)

	_, ok, err = s.Store().Get(t.Context(), "/build/app.js", &filestorage.GetFileOptions{WithContents: true})
	require.NoError(t, err)
	require.False(t, ok)

	list, err := s.Store().List(t.Context(), "/img", nil, &filestorage.ListOptions{Recursive: true, WithFiles: true})
	require.NoError(t, err)
	paths := make([]string, 0, len(list.Files))
	for _, f := range list.Files {
		paths = append(paths, f.FullPath)
	}
	require.ElementsMatch(t, []string{"/img/icons/Grafana.svg", "/img/bg/p1.png"}, paths)
}
