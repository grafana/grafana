package appsettings

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	k8serrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/grafana/grafana/pkg/util/errhttp"
)

// maxResourceBodySize is the largest request body forwarded to the plugin, as
// for the legacy plugin resource endpoint. A variable so tests can lower it.
var maxResourceBodySize int64 = 128 * 1024 * 1024 // 128 MiB

type resourcesHandler struct {
	backend  pluginBackend
	settings SettingsReader
}

func (r *resourcesHandler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	settings, secure, err := r.settings(req.Context())
	if err != nil {
		_ = errhttp.Write(req.Context(), err, w)
		return
	}
	r.backend.ServeResources(w, req, settings, secure)
}

// limitResourceBody applies the same limit and HTTP error mapping whether
// Grafana or the plugin SDK reads the body.
func limitResourceBody(w http.ResponseWriter, req *http.Request, metric *subresourceMetric) io.ReadCloser {
	return &resourceBody{
		ReadCloser: http.MaxBytesReader(w, req.Body, maxResourceBodySize),
		ctx:        req.Context(),
		metric:     metric,
	}
}

type resourceBody struct {
	io.ReadCloser
	ctx    context.Context
	metric *subresourceMetric
}

func (b *resourceBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == nil || err == io.EOF { //nolint:errorlint // Only a bare EOF ends the request body successfully.
		return n, err
	}
	b.metric.SetError()
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return n, k8serrors.NewRequestEntityTooLargeError(err.Error())
	}
	logger.FromContext(b.ctx).Error("Failed to read request body", "error", err)
	return n, k8serrors.NewInternalError(errors.New("failed to read request body"))
}

func resourceRequest(req *http.Request) (*http.Request, error) {
	const slug = "/app/instance/resources"
	idx := strings.Index(req.URL.Path, slug)
	if idx < 0 {
		return nil, fmt.Errorf("expected resources path") // 400?
	}

	clonedReq := req.Clone(req.Context())
	rawURL := strings.TrimLeft(req.URL.Path[idx+len(slug):], "/")

	clonedReq.URL = &url.URL{
		Path:     rawURL,
		RawQuery: clonedReq.URL.RawQuery,
	}

	return clonedReq, nil
}
