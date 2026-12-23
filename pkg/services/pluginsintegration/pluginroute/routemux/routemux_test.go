package routemux

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/kube-openapi/pkg/spec3"

	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	manifestroutes "github.com/grafana/grafana-plugin-sdk-go/v3/routes"
)

// A path with an encoded slash is never served by a route, since ServeMux and
// the API server's authorization would split it differently, so it reaches the
// API server as it was sent. Other escapes are matched as ServeMux matches them.
func TestWrapEscapedPaths(t *testing.T) {
	kinds := map[string]sdkmanifest.KindDefinition{"Thing": namespacedKind("things")}
	paths := map[string]spec3.PathProps{
		"/report": {Get: &spec3.Operation{}},
		"/namespaces/{namespace}/things/{name}/logs": {Get: &spec3.Operation{}},
	}
	routes, problems := parseVersion(t, kinds, paths)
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
		// The API server would authorize these for namespace default and
		// resource zzz, or for subresource two, not for what the route serves.
		{method: http.MethodGet, path: root + "namespaces/default/things/one%2Ftwo/logs", code: apiServer},
		{method: http.MethodGet, path: root + "namespaces/default%2Fzzz/things/one/logs", code: apiServer},
		{method: http.MethodGet, path: root + "namespaces/default%2fzzz/things/one/logs", code: apiServer},
		{
			method: http.MethodGet, path: root + "namespaces/default/things/%6fne/logs",
			code: http.StatusOK, route: "/namespaces/{namespace}/things/{name}/logs", name: "one",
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

// The custom route metrics label a route by its path below the version, or
// below the namespace, as they always have, so dashboards keep matching.
func TestMetricPath(t *testing.T) {
	get := spec3.PathProps{Get: &spec3.Operation{}}
	routes, problems := parseVersion(t, map[string]sdkmanifest.KindDefinition{"Thing": namespacedKind("things")}, map[string]spec3.PathProps{
		"/report":                         get,
		"/namespaces/{namespace}/widgets": get,
		"/namespaces/{namespace}/things/{name}/reload": get,
	})
	require.Empty(t, problems)
	got := map[string]string{}
	for _, route := range routes {
		got[route.Declared] = metricPath(route)
	}
	require.Equal(t, map[string]string{
		"/report":                         "report",
		"/namespaces/{namespace}/widgets": "widgets",
		"/namespaces/{namespace}/things/{name}/reload": "things/{name}/reload",
	}, got)
}
