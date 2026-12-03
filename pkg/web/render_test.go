package web_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"

	_ "github.com/grafana/grafana/pkg/api/response"
	"github.com/grafana/grafana/pkg/web"
)

func TestRendererFS(t *testing.T) {
	m := web.New()
	m.UseMiddleware(web.RendererFS(fstest.MapFS{
		"hello.html": {Data: []byte("Hello [[.]]")},
	}, "[[", "]]"))
	m.Get("/", func(c *web.Context) {
		c.HTML(http.StatusOK, "hello", "embed")
	})

	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "Hello embed", rec.Body.String())
}
