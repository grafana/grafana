package plugins

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRequestSubURL(t *testing.T) {
	for _, tc := range []struct{ name, url, original, forwarded, want string }{
		{name: "root", url: "/api/plugins/my-app/settings"},
		{name: "path prefix", url: "/grafana/api/plugins/my-app/settings", want: "/grafana"},
		{name: "API segment in prefix", url: "/api/gateway/api/plugins/my-app/settings", want: "/api/gateway"},
		{name: "adjacent API segments", url: "/api/api/plugins/my-app/settings", want: "/api"},
		{name: "nested prefix", url: "/orgs/one/grafana/api/plugins/my-app/settings", want: "/orgs/one/grafana"},
		{name: "router stripped prefix", url: "/api/plugins/my-app/settings", original: "/grafana/api/plugins/my-app/settings?x=1", want: "/grafana"},
		{name: "proxy stripped prefix", url: "/api/plugins/my-app/settings", forwarded: "/external/grafana/", want: "/external/grafana"},
		{name: "proxy prefix takes precedence", url: "/internal/api/plugins/my-app/settings", forwarded: "/public", want: "/public"},
		{name: "forwarding chain", url: "/api/plugins/my-app/settings", forwarded: "/public, /internal", want: "/public"},
		{name: "reject external URL", url: "/grafana/api/plugins/my-app/settings", forwarded: "//other.example", want: "/grafana"},
		{name: "reject query", url: "/grafana/api/plugins/my-app/settings", forwarded: "/prefix?next=evil", want: "/grafana"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, tc.url, nil)
			if tc.original != "" {
				r.RequestURI = tc.original
			}
			r.Header.Set("X-Forwarded-Prefix", tc.forwarded)
			require.Equal(t, tc.want, requestSubURL(r))
		})
	}
}
