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
		if i := legacyPathStart(original.Path); i >= 0 {
			return original.Path[:i]
		}
	}
	if i := legacyPathStart(r.URL.Path); i >= 0 {
		return r.URL.Path[:i]
	}
	return ""
}

func legacyPathStart(p string) int {
	for i := 0; i < len(p); {
		next := strings.Index(p[i:], "/api/")
		if next < 0 {
			return -1
		}
		i += next
		if _, ok := ParsePath(p[i:]); ok {
			return i
		}
		i++
	}
	return -1
}
