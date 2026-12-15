package plugins

import (
	"net/http"
	"net/url"
	"path"
	"strings"
)

func requestSubURL(r *http.Request) string {
	// A trusted reverse proxy may strip the public prefix before routing here.
	if prefix := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Prefix"), ",")[0]); prefix != "" {
		if strings.HasPrefix(prefix, "/") && !strings.HasPrefix(prefix, "//") && !strings.ContainsAny(prefix, "\\?#") {
			return strings.TrimSuffix(path.Clean(prefix), "/")
		}
	}
	// Grafana's router strips its URL prefix but retains the original RequestURI.
	if original, err := url.ParseRequestURI(r.RequestURI); err == nil {
		if i := strings.Index(original.Path, "/api/"); i >= 0 {
			return original.Path[:i]
		}
	}
	if i := strings.Index(r.URL.Path, "/api/"); i >= 0 {
		return r.URL.Path[:i]
	}
	return ""
}
