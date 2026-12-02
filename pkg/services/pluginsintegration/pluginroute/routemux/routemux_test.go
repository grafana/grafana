package routemux

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/kube-openapi/pkg/spec3"

	"github.com/grafana/grafana-app-sdk/app"
	manifestroutes "github.com/grafana/grafana-app-sdk/routes"
)

// Every escaped path goes through the route mux, so one that no route matches
// must reach the API server as it was sent, not be cleaned or redirected by
// ServeMux, while one that a route matches is still served by it.
func TestWrapEscapedPaths(t *testing.T) {
	version := app.ManifestVersion{
		Name:  "v1",
		Kinds: []app.ManifestVersionKind{{Kind: "Thing", Resource: "things", Scope: "Namespaced"}},
		OpenAPI: app.ManifestVersionOpenAPI{Paths: map[string]spec3.PathProps{
			"/report": {Get: &spec3.Operation{}},
			"/namespaces/{namespace}/things/{name}/logs": {Get: &spec3.Operation{}},
		}},
	}
	routes, problems := manifestroutes.Parse(version, manifestroutes.Options{})
	require.Empty(t, problems)
	const apiServer = 299
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(apiServer) })
	handler := Wrap("g.ext.grafana.app", []Version{{Name: "v1", Routes: routes}}, func(_ schema.GroupVersion, route manifestroutes.Route) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Route", route.Declared)
			w.Header().Set("Name", r.PathValue(manifestroutes.NameParameter))
		})
	}, next, prometheus.NewRegistry())

	root := "/apis/g.ext.grafana.app/v1/"
	for _, tc := range []struct {
		method, path string
		code         int
		route, name  string
		allow        string
	}{
		{method: http.MethodGet, path: root + "namespaces/default/things/a%2Fb", code: apiServer},
		{method: http.MethodGet, path: root + "namespaces/default/things//a%2Fb", code: apiServer},
		{method: http.MethodGet, path: root + "namespaces/default/things/./a%2Fb", code: apiServer},
		{method: http.MethodDelete, path: root + "namespaces/default/things/a%2Fb", code: apiServer},
		{method: http.MethodGet, path: root + "%72eport", code: http.StatusOK, route: "/report"},
		{method: http.MethodPost, path: root + "%72eport", code: http.StatusMethodNotAllowed, allow: "GET, HEAD"},
		{
			method: http.MethodGet, path: root + "namespaces/default/things/one%2Ftwo/logs",
			code: http.StatusOK, route: "/namespaces/{namespace}/things/{name}/logs", name: "one/two",
		},
		// Without escapes only the index's candidates reach the mux, as before.
		{method: http.MethodGet, path: root + "namespaces/default/things//ab", code: apiServer},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
			require.Equal(t, tc.code, rec.Code)
			require.Equal(t, tc.route, rec.Header().Get("Route"))
			require.Equal(t, tc.name, rec.Header().Get("Name"))
			require.Equal(t, tc.allow, rec.Header().Get("Allow"))
		})
	}
}
