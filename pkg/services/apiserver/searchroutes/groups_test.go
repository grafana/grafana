package searchroutes

import (
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestBuildForServedGroups(t *testing.T) {
	gv := schema.GroupVersion{Group: "example.grafana.app", Version: "v1"}
	served := map[schema.GroupVersion]bool{gv: true}
	widget := func(search *manifest.Search, fields ...manifest.SearchField) manifest.KindDefinition {
		return manifest.KindDefinition{
			Resource: "widgets", Plural: "widgets",
			Capabilities: manifest.KindCapabilities{Search: search},
			Versions:     map[string]manifest.VersionedKindDefinition{gv.Version: {SearchFields: fields}},
		}
	}
	group := func(version manifest.VersionDefinition, kinds map[string]manifest.KindDefinition) []manifest.GroupDefinition {
		return []manifest.GroupDefinition{{Group: gv.Group, PreferredVersion: gv.Version, Versions: []manifest.VersionDefinition{version}, Kinds: kinds}}
	}
	v1 := manifest.VersionDefinition{Name: gv.Version, Served: true}
	field := manifest.SearchField{Name: "owner", Path: "spec.owner", Type: "string", Capabilities: []string{"filter"}}

	build := func(t *testing.T, groups []manifest.GroupDefinition, hybrid bool) []string {
		t.Helper()
		routes, err := BuildForServedGroups(groups, served, true, false, nil, fakeClient{}, Options{HybridEnabled: hybrid})
		require.NoError(t, err)
		return paths(routes)[gv.String()]
	}

	t.Run("a namespaced kind gets search", func(t *testing.T) {
		require.Equal(t, []string{"widgets/search"}, build(t, group(v1, map[string]manifest.KindDefinition{"Widget": widget(nil, field)}), false))
	})
	t.Run("a kind that opts out has no search", func(t *testing.T) {
		require.Empty(t, build(t, group(v1, map[string]manifest.KindDefinition{"Widget": widget(&manifest.Search{Endpoint: new(false)})}), false))
	})
	t.Run("a kind that opts in has hybrid search", func(t *testing.T) {
		got := build(t, group(v1, map[string]manifest.KindDefinition{"Widget": widget(&manifest.Search{Hybrid: new(true)})}), true)
		require.Len(t, got, 2)
		require.Contains(t, got, "widgets/search")
	})
	t.Run("a cluster-scoped kind has no search", func(t *testing.T) {
		kind := widget(nil)
		kind.ClusterScoped = &manifest.ClusterScopedKind{}
		require.Empty(t, build(t, group(v1, map[string]manifest.KindDefinition{"Widget": kind}), false))
	})
	t.Run("a version that rewrites to another is skipped", func(t *testing.T) {
		rewrite := manifest.VersionDefinition{Name: gv.Version, Served: true, Rewrite: "v0"}
		require.Empty(t, build(t, group(rewrite, map[string]manifest.KindDefinition{"Widget": widget(nil)}), false))
	})
	t.Run("search fields that diverge across versions are an error, not a panic", func(t *testing.T) {
		kind := widget(nil, field)
		changed := field
		changed.Type = "int64"
		kind.Versions["v2"] = manifest.VersionedKindDefinition{SearchFields: []manifest.SearchField{changed}}
		groups := group(v1, map[string]manifest.KindDefinition{"Widget": kind})
		groups[0].Versions = append(groups[0].Versions, manifest.VersionDefinition{Name: "v2", Served: true})
		_, err := BuildForServedGroups(groups, served, true, false, nil, fakeClient{}, Options{})
		require.ErrorContains(t, err, "diverges across versions")
	})
}
