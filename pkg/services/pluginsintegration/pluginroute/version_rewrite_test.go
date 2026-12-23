package pluginroute

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	sdkmanifest "github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
)

func rewriteManifest() sdkmanifest.GroupDefinition {
	return sdkmanifest.GroupDefinition{
		Group: "sample.grafana.app",
		Versions: []sdkmanifest.VersionDefinition{
			{Name: "v1", Served: true},
			{Name: "v1alpha1", Rewrite: "v1"},
		},
		Kinds: map[string]sdkmanifest.KindDefinition{
			"Thing": {Resource: "things", Plural: "things", Versions: inVersions(sdkmanifest.VersionedKindDefinition{}, "v1")},
		},
	}
}

func TestWithVersionRewrites(t *testing.T) {
	var got string
	h := withVersionRewrites(rewriteManifest(), http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r.URL.Path
	}))

	for path, want := range map[string]string{
		"/apis/sample.grafana.app/v1alpha1":                              "/apis/sample.grafana.app/v1",
		"/apis/sample.grafana.app/v1alpha1/namespaces/default/things/a":  "/apis/sample.grafana.app/v1/namespaces/default/things/a",
		"/openapi/v3/apis/sample.grafana.app/v1alpha1":                   "/openapi/v3/apis/sample.grafana.app/v1",
		"/apis/sample.grafana.app/v1/namespaces/default/things/a":        "/apis/sample.grafana.app/v1/namespaces/default/things/a",
		"/apis/sample.grafana.app/v1alpha10/namespaces/default/things/a": "/apis/sample.grafana.app/v1alpha10/namespaces/default/things/a",
		"/apis/other.grafana.app/v1alpha1/namespaces/default/things/a":   "/apis/other.grafana.app/v1alpha1/namespaces/default/things/a",
		"/apis/sample.grafana.app/v1/namespaces/default/things/v1alpha1": "/apis/sample.grafana.app/v1/namespaces/default/things/v1alpha1",
		"/apis/sample.grafana.app":                                       "/apis/sample.grafana.app",
	} {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			h.ServeHTTP(httptest.NewRecorder(), req)
			require.Equal(t, want, got)
			require.Equal(t, path, req.URL.Path, "the caller's request is not changed")
		})
	}
}

func TestValidateVersionRewrites(t *testing.T) {
	require.NoError(t, ValidateManifest("sample-app", rewriteManifest()))

	for name, change := range map[string]func(*sdkmanifest.GroupDefinition){
		"unknown target":  func(m *sdkmanifest.GroupDefinition) { m.Versions[1].Rewrite = "v2" },
		"unserved target": func(m *sdkmanifest.GroupDefinition) { m.Versions[0].Served = false },
		"served rewrite":  func(m *sdkmanifest.GroupDefinition) { m.Versions[1].Served = true },
		"rewrite of a rewrite": func(m *sdkmanifest.GroupDefinition) {
			m.Versions = append(m.Versions, sdkmanifest.VersionDefinition{Name: "v0alpha1", Rewrite: "v1alpha1"})
		},
		"kinds of its own": func(m *sdkmanifest.GroupDefinition) {
			editKind(m, "Thing", func(k *sdkmanifest.KindDefinition) { k.Versions["v1alpha1"] = k.Versions["v1"] })
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := rewriteManifest()
			change(&m)
			require.Error(t, ValidateManifest("sample-app", m))
		})
	}
}
