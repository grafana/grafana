package routemux

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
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
