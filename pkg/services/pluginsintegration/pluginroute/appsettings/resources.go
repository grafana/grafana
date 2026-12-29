package appsettings

import (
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

// readResourceBody reads the body to forward. A body over the limit is a
// request entity too large error.
func readResourceBody(w http.ResponseWriter, req *http.Request) ([]byte, error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxResourceBodySize))
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return nil, k8serrors.NewRequestEntityTooLargeError(err.Error())
	}
	if err != nil {
		logger.FromContext(req.Context()).Error("Failed to read request body", "error", err)
	}
	return body, err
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
