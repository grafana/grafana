package sources

import (
	"io"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/plugins"
)

func TestIOFSSource(t *testing.T) {
	base := filepath.Join("static", "app", "plugins")
	src := NewIOFSSource(plugins.ClassCore, base, fstest.MapFS{
		"datasource/loki/plugin.json":  {Data: []byte(`{"id":"loki","type":"datasource","name":"Loki"}`)},
		"datasource/loki/img/logo.svg": {Data: []byte("<svg/>")},
		"panel/text/plugin.json":       {Data: []byte(`{"id":"text","type":"panel","name":"Text"}`)},
		"panel/broken/plugin.json":     {Data: []byte(`{`)},
		"panel/text/node_modules/x/plugin.json": {
			Data: []byte(`{"id":"ignored","type":"panel","name":"Ignored"}`),
		},
		"datasource/graphite/plugin.json":      {Data: []byte(`{"id":"graphite","type":"datasource","name":"Graphite (source)"}`)},
		"datasource/graphite/dist/plugin.json": {Data: []byte(`{"id":"graphite","type":"datasource","name":"Graphite"}`)},
		"datasource/graphite/dist/module.js":   {Data: []byte("js")},
	})

	require.Equal(t, plugins.ClassCore, src.PluginClass(t.Context()))
	sig, ok := src.DefaultSignature(t.Context(), "loki")
	require.True(t, ok)
	require.Equal(t, plugins.SignatureStatusInternal, sig.Status)

	bundles, err := src.Discover(t.Context())
	require.NoError(t, err)

	found := map[string]plugins.FoundPlugin{}
	for _, b := range bundles {
		require.Empty(t, b.Children)
		found[b.Primary.JSONData.ID] = b.Primary
	}
	require.Len(t, found, 3)
	require.Len(t, bundles, 3)

	loki := found["loki"]
	require.Equal(t, filepath.Join(base, "datasource", "loki"), loki.FS.Base())
	f, err := loki.FS.Open(filepath.Join("img", "logo.svg"))
	require.NoError(t, err)
	data, err := io.ReadAll(f)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	require.Equal(t, "<svg/>", string(data))

	require.Equal(t, filepath.Join(base, "panel", "text"), found["text"].FS.Base())

	graphite := found["graphite"]
	require.Equal(t, "Graphite", graphite.JSONData.Name)
	require.Equal(t, filepath.Join(base, "datasource", "graphite", "dist"), graphite.FS.Base())
	f, err = graphite.FS.Open("module.js")
	require.NoError(t, err)
	require.NoError(t, f.Close())
}
