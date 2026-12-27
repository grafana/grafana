package definition

import (
	"testing"

	"github.com/grafana/grafana-app-sdk/app"
	"github.com/stretchr/testify/require"
	"k8s.io/kube-openapi/pkg/spec3"
)

// app-sdk refuses a group with a custom route that has no operationId, and
// Grafana serves such a route, so the conversion keeps it, still unnamed.
func TestGroupFromAppManifestKeepsUnnamedRoutes(t *testing.T) {
	unnamed := &spec3.Operation{OperationProps: spec3.OperationProps{Summary: "stats"}}
	m := &app.ManifestData{
		AppName: "things", Group: "things.ext.grafana.app", PreferredVersion: "v1",
		Versions: []app.ManifestVersion{{
			Name: "v1", Served: true,
			Kinds: []app.ManifestVersionKind{{Kind: "Thing", Plural: "Things", Scope: "Namespaced"}},
			OpenAPI: app.ManifestVersionOpenAPI{Paths: map[string]spec3.PathProps{
				"/namespaces/{namespace}/summary": {Get: &spec3.Operation{OperationProps: spec3.OperationProps{OperationId: "getSummary"}}},
				"/namespaces/{namespace}/stats":   {Get: unnamed},
			}},
		}},
	}

	group, err := GroupFromAppManifest(m)
	require.NoError(t, err)
	paths := group.Versions[0].OpenAPI.Paths
	require.Equal(t, "getSummary", paths["/namespaces/{namespace}/summary"].Get.OperationId)
	stats := paths["/namespaces/{namespace}/stats"].Get
	require.NotNil(t, stats, "an unnamed route is still served")
	require.Empty(t, stats.OperationId, "and is not given a name")
	require.Equal(t, "stats", stats.Summary)
	require.Empty(t, unnamed.OperationId, "the manifest is not changed")
}

// A kind version without a schema is served with the plugin SDK's default
// schema, so it must have none after the conversion.
func TestGroupFromAppManifestLeavesAMissingSchemaUnset(t *testing.T) {
	group, err := GroupFromAppManifest(&app.ManifestData{
		AppName: "things", Group: "things.ext.grafana.app", PreferredVersion: "v1",
		Versions: []app.ManifestVersion{{
			Name: "v1", Served: true,
			Kinds: []app.ManifestVersionKind{{Kind: "Thing", Plural: "Things", Scope: "Namespaced"}},
		}},
	})
	require.NoError(t, err)
	require.Nil(t, group.Kinds["Thing"].Versions["v1"].Schema)
}

func TestGroupFromAppManifestMissing(t *testing.T) {
	_, err := GroupFromAppManifest(nil)
	require.Error(t, err)
}

func TestGroupFromAppManifestRefusesAKindThatMovesBetweenVersions(t *testing.T) {
	version := func(name, plural, scope string) app.ManifestVersion {
		return app.ManifestVersion{Name: name, Served: true,
			Kinds: []app.ManifestVersionKind{{Kind: "Thing", Plural: plural, Scope: scope}}}
	}
	for name, v2 := range map[string]app.ManifestVersion{
		"resource": version("v2", "Widgets", "Namespaced"),
		"scope":    version("v2", "Things", "Cluster"),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := GroupFromAppManifest(&app.ManifestData{
				AppName: "things", Group: "things.ext.grafana.app", PreferredVersion: "v1",
				Versions: []app.ManifestVersion{version("v1", "Things", "Namespaced"), v2},
			})
			require.ErrorContains(t, err, `kind "Thing"`)
		})
	}
}

func TestGroupFromAppManifestServingNoVersion(t *testing.T) {
	for name, versions := range map[string][]app.ManifestVersion{
		"no versions":   nil,
		"only unserved": {{Name: "v1", Served: false}},
	} {
		t.Run(name, func(t *testing.T) {
			group, err := GroupFromAppManifest(&app.ManifestData{
				AppName: "things", Group: "things.ext.grafana.app", PreferredVersion: "v1", Versions: versions,
			})
			require.NoError(t, err)
			require.Empty(t, group.PreferredVersion)
			for _, v := range group.Versions {
				require.False(t, v.Served)
			}
		})
	}
}
