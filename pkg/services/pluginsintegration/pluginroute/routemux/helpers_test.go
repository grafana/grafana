package routemux

import (
	"testing"

	"k8s.io/kube-openapi/pkg/spec3"

	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	manifestroutes "github.com/grafana/grafana-plugin-sdk-go/v3/routes"
)

const testVersion = "v1"

// parseVersion parses the routes of version v1 of a group holding kinds, whose
// version paths are paths.
func parseVersion(t testing.TB, kinds map[string]manifest.KindDefinition, paths map[string]spec3.PathProps) ([]manifestroutes.Route, []manifestroutes.Problem) {
	t.Helper()
	group := manifest.GroupDefinition{
		Group:    "g.ext.grafana.app",
		Versions: []manifest.VersionDefinition{{Name: testVersion, OpenAPI: manifest.VersionOpenAPI{Paths: paths}}},
		Kinds:    kinds,
	}
	return manifestroutes.Parse(group, testVersion, manifestroutes.Options{})
}

// namespacedKind is a namespaced kind served in v1.
func namespacedKind(resource string) manifest.KindDefinition {
	return manifest.KindDefinition{Resource: resource, Versions: map[string]manifest.VersionedKindDefinition{testVersion: {}}}
}

// clusterKind is a cluster-scoped kind served in v1.
func clusterKind(resource string) manifest.KindDefinition {
	kind := namespacedKind(resource)
	kind.ClusterScoped = &manifest.ClusterScopedKind{}
	return kind
}
