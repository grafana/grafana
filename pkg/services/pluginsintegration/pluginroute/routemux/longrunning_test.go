package routemux

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/kube-openapi/pkg/spec3"

	"github.com/grafana/grafana-app-sdk/app"
	manifestroutes "github.com/grafana/grafana-app-sdk/routes"
)

const testLongRunning = "x-long"

func isTestLongRunning(op *spec3.Operation) bool {
	_, ok := op.Extensions[testLongRunning]
	return ok
}

func TestLongRunning(t *testing.T) {
	long := &spec3.Operation{}
	long.AddExtension(testLongRunning, true)
	short := &spec3.Operation{}

	version := app.ManifestVersion{
		Name:  "v1",
		Kinds: []app.ManifestVersionKind{{Kind: "Thing", Plural: "Things", Resource: "things", Scope: "Namespaced"}},
		OpenAPI: app.ManifestVersionOpenAPI{Paths: map[string]spec3.PathProps{
			"/stream":                         {Get: long, Post: short},
			"/report":                         {Get: short},
			"/files/{path:*}":                 {Get: long},
			"/tail":                           {Get: long, Head: short},
			"/namespaces/{namespace}/follow":  {Post: long},
			"/namespaces/{namespace}/widgets": {Get: short},
			"/namespaces/{namespace}/things/{name}/logs": {Get: long},
		}},
	}
	routes, problems := manifestroutes.Parse(version, manifestroutes.Options{})
	require.Empty(t, problems)

	isLong := LongRunning("g.ext.grafana.app", []Version{{Name: "v1", Routes: routes}}, isTestLongRunning)
	require.NotNil(t, isLong)

	root := "/apis/g.ext.grafana.app/v1/"
	for _, tc := range []struct {
		method, path string
		want         bool
	}{
		{http.MethodGet, root + "stream", true},
		{http.MethodPost, root + "stream", false},
		{http.MethodGet, root + "report", false},
		{http.MethodGet, root + "files/a/b.txt", true},
		// HEAD is served by the GET operation unless it declares its own.
		{http.MethodHead, root + "stream", true},
		{http.MethodHead, root + "tail", false},
		{http.MethodPost, root + "namespaces/default/follow", true},
		{http.MethodGet, root + "namespaces/default/follow", false},
		{http.MethodGet, root + "namespaces/default/widgets", false},
		{http.MethodGet, root + "namespaces/default/things/thing-1/logs", true},
		{http.MethodGet, root + "namespaces/default/things/thing-1", false},
		{http.MethodGet, root + "stream/extra", false},
		{http.MethodGet, "/apis/g.ext.grafana.app/v2/stream", false},
		{http.MethodGet, "/apis/other.ext.grafana.app/v1/stream", false},
	} {
		require.Equal(t, tc.want, isLong(httptest.NewRequest(tc.method, tc.path, nil)), "%s %s", tc.method, tc.path)
	}
}

func TestLongRunningNone(t *testing.T) {
	version := app.ManifestVersion{
		Name:    "v1",
		OpenAPI: app.ManifestVersionOpenAPI{Paths: map[string]spec3.PathProps{"/report": {Get: &spec3.Operation{}}}},
	}
	routes, problems := manifestroutes.Parse(version, manifestroutes.Options{})
	require.Empty(t, problems)
	require.Nil(t, LongRunning("g.ext.grafana.app", []Version{{Name: "v1", Routes: routes}}, isTestLongRunning))
}

func TestLongRunningMatchesServedRoute(t *testing.T) {
	long := &spec3.Operation{}
	long.AddExtension(testLongRunning, true)
	short := &spec3.Operation{}
	version := app.ManifestVersion{
		Name:  "v1",
		Kinds: []app.ManifestVersionKind{{Kind: "Thing", Resource: "things", Scope: "Namespaced"}},
		OpenAPI: app.ManifestVersionOpenAPI{Paths: map[string]spec3.PathProps{
			"/%73tream":                        {Get: long},
			"/stream":                          {Post: short},
			"/%66iles/{path:*}":                {Get: long},
			"/files/latest":                    {Get: short},
			"/reports/{id}":                    {Get: short},
			"/reports/latest":                  {Get: long},
			"/tail/{id}":                       {Get: long},
			"/tail/latest":                     {Head: short},
			"/a%2Fb":                           {Get: long},
			"/%25stream":                       {Get: long},
			"/namespaces/{namespace}/%66ollow": {Post: long},
			"/namespaces/{namespace}/things/{name}/%6cogs": {Get: long},
		}},
	}
	routes, problems := manifestroutes.Parse(version, manifestroutes.Options{})
	require.Empty(t, problems)
	versions := []Version{{Name: "v1", Routes: routes}}
	check := LongRunning("g.ext.grafana.app", versions, isTestLongRunning)
	handler := Wrap("g.ext.grafana.app", versions, func(_ schema.GroupVersion, route manifestroutes.Route) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ops := manifestroutes.Operations(&route.Operations)
			op := ops[r.Method]
			if r.Method == http.MethodHead && op == nil {
				op = ops[http.MethodGet]
			}
			if isTestLongRunning(op) {
				w.Header().Set("Long-Running", "true")
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}, http.NotFoundHandler(), prometheus.NewRegistry())

	root := "/apis/g.ext.grafana.app/v1/"
	for _, tc := range []struct {
		method, path string
		want         bool
	}{
		{http.MethodGet, root + "stream", true},
		{http.MethodHead, root + "stream", true},
		{http.MethodPost, root + "stream", false},
		{http.MethodGet, root + "%73tream", true},
		{http.MethodGet, root + "files/a/b.txt", true},
		{http.MethodGet, root + "files/latest", false},
		{http.MethodHead, root + "files/latest", false},
		{http.MethodGet, root + "reports/other", false},
		{http.MethodGet, root + "reports/latest", true},
		{http.MethodGet, root + "tail/latest", true},
		{http.MethodHead, root + "tail/latest", false},
		{http.MethodGet, root + "tail/other", true},
		{http.MethodHead, root + "tail/other", true},
		// An encoded slash is never a route's, even one declared with it.
		{http.MethodGet, root + "a%2Fb", false},
		{http.MethodGet, root + "%25stream", true},
		{http.MethodPost, root + "namespaces/default/follow", true},
		{http.MethodGet, root + "namespaces/default/things/one/logs", true},
		{http.MethodGet, root + "namespaces/team%2Fa/things/one/logs", false},
		{http.MethodGet, root + "namespaces/default/things/one%2Ftwo/logs", false},
		{http.MethodGet, root + "namespaces/default/things/%6fne/logs", true},
		{http.MethodGet, "/apis/g.ext.grafana.app/%761/stream", true},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			code := http.StatusNoContent
			if strings.Contains(tc.path, "%2F") {
				code = http.StatusNotFound // served by the API server
			}
			require.Equal(t, code, rec.Code)
			require.Equal(t, tc.want, rec.Header().Get("Long-Running") == "true")
			require.Equal(t, tc.want, check(req))
		})
	}

	t.Run("allow header includes escaped aliases", func(t *testing.T) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, root+"stream", nil))
		require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
		require.Equal(t, "GET, HEAD, POST", rec.Header().Get("Allow"))
	})
}
