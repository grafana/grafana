package routemux

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/kube-openapi/pkg/spec3"

	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
)

// BenchmarkLongRunning measures the check the API server's filters run, several
// times, on every request a group serves.
func BenchmarkLongRunning(b *testing.B) {
	long := &spec3.Operation{}
	long.AddExtension(testLongRunning, true)
	short := &spec3.Operation{}
	kinds := map[string]sdkmanifest.KindDefinition{"Thing": namespacedKind("things")}
	paths := map[string]spec3.PathProps{
		"/stream":                         {Get: long, Post: short},
		"/report":                         {Get: short},
		"/files/{path:*}":                 {Get: short},
		"/namespaces/{namespace}/widgets": {Get: short, Post: short},
		"/namespaces/{namespace}/things/{name}/reload": {Post: short},
		"/namespaces/{namespace}/things/{name}/logs":   {Get: long},
	}
	routes, problems := parseVersion(b, kinds, paths)
	require.Empty(b, problems)
	isLong := LongRunning("g.ext.grafana.app", []Version{{Name: "v1", Routes: routes}}, isTestLongRunning)

	root := "/apis/g.ext.grafana.app/v1/"
	for _, bc := range []struct {
		name, method, path string
		want               bool
	}{
		{"kind list", http.MethodGet, root + "namespaces/default/things", false},
		{"kind get", http.MethodGet, root + "namespaces/default/things/thing-1", false},
		{"kind create", http.MethodPost, root + "namespaces/default/things", false},
		{"short route", http.MethodGet, root + "report", false},
		{"short wildcard route", http.MethodGet, root + "files/a/b/c.txt", false},
		{"short namespaced route", http.MethodPost, root + "namespaces/default/widgets", false},
		{"short method of a long route", http.MethodPost, root + "stream", false},
		{"long route", http.MethodGet, root + "stream", true},
		{"long kind route", http.MethodGet, root + "namespaces/default/things/thing-1/logs", true},
	} {
		req := httptest.NewRequest(bc.method, bc.path, nil)
		require.Equal(b, bc.want, isLong(req), bc.name)
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				isLong(req)
			}
		})
	}
}
