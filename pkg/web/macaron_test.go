package web_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	_ "github.com/grafana/grafana/pkg/api/response" // Provides web's handler adapter.
	"github.com/grafana/grafana/pkg/web"
)

func TestMuxEnvironment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "index.html")
	require.NoError(t, os.WriteFile(path, []byte("original"), 0o600))
	render := web.Renderer(dir, "[[", "]]")
	require.NoError(t, os.WriteFile(path, []byte("updated"), 0o600))

	for _, tc := range []struct {
		name string
		mux  *web.Mux
		json string
		html string
	}{
		{"default", web.New(), "[\n  1\n]\n", "updated"},
		{"production", web.NewWithEnv(web.PROD), "[1]\n", "original"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.mux.UseMiddleware(render)
			tc.mux.Get("/json", func(ctx *web.Context) { ctx.JSON(http.StatusOK, []int{1}) })
			tc.mux.Get("/html", func(ctx *web.Context) { ctx.HTML(http.StatusOK, "index", nil) })

			for path, want := range map[string]string{"/json": tc.json, "/html": tc.html} {
				rec := httptest.NewRecorder()
				tc.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
				assert.Equal(t, want, rec.Body.String(), path)
			}
		})
	}
}
