package keysroutes

import (
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/v3/manifest"
	"github.com/stretchr/testify/assert"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// A plugin SDK group is mounted by the same rules as an app manifest.
func TestBuildForServedGroups_MountingRules(t *testing.T) {
	gv := schema.GroupVersion{Group: "example.grafana.app", Version: "v1"}
	served := map[schema.GroupVersion]bool{gv: true}
	widget := manifest.KindDefinition{
		Resource: "widgets", Plural: "widgets",
		Versions: map[string]manifest.VersionedKindDefinition{gv.Version: {}},
	}
	widgetOptedOut := widget
	widgetOptedOut.Capabilities.Storage = &manifest.Storage{ListKeys: new(false)}
	cluster := manifest.KindDefinition{
		Resource: "clusters", Plural: "clusters", ClusterScoped: &manifest.ClusterScopedKind{},
		Versions: map[string]manifest.VersionedKindDefinition{gv.Version: {}},
	}
	group := func(version manifest.VersionDefinition, kinds map[string]manifest.KindDefinition) []manifest.GroupDefinition {
		return []manifest.GroupDefinition{{Group: gv.Group, Versions: []manifest.VersionDefinition{version}, Kinds: kinds}}
	}
	v1 := manifest.VersionDefinition{Name: gv.Version, Served: true}

	for name, tc := range map[string]struct {
		groups []manifest.GroupDefinition
		served map[schema.GroupVersion]bool
		want   []string
	}{
		"namespaced kind is mounted": {
			groups: group(v1, map[string]manifest.KindDefinition{"Widget": widget}),
			want:   []string{"widgets/list-keys"},
		},
		"kind opting out is skipped": {
			groups: group(v1, map[string]manifest.KindDefinition{"Widget": widgetOptedOut}),
		},
		"cluster-scoped kind is skipped": {
			groups: group(v1, map[string]manifest.KindDefinition{"Widget": widget, "Cluster": cluster}),
			want:   []string{"widgets/list-keys"},
		},
		"unserved version is skipped": {
			groups: group(manifest.VersionDefinition{Name: gv.Version}, map[string]manifest.KindDefinition{"Widget": widget}),
		},
		"version the host does not serve is skipped": {
			groups: group(v1, map[string]manifest.KindDefinition{"Widget": widget}),
			served: map[schema.GroupVersion]bool{},
		},
		"version that rewrites to another is skipped": {
			groups: group(manifest.VersionDefinition{Name: gv.Version, Served: true, Rewrite: "v0"},
				map[string]manifest.KindDefinition{"Widget": widget}),
		},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.served == nil {
				tc.served = served
			}
			routes := BuildForServedGroups(tc.groups, tc.served, true, nil, fakeStore{})
			if tc.want == nil {
				assert.Empty(t, paths(routes))
				assert.Empty(t, namespacedPaths(routes))
				return
			}
			assert.Equal(t, tc.want, paths(routes)[gv.String()])
			assert.Equal(t, tc.want, namespacedPaths(routes)[gv.String()])
		})
	}
}

func TestBuildForServedGroups_Disabled(t *testing.T) {
	gv := schema.GroupVersion{Group: "example.grafana.app", Version: "v1"}
	groups := []manifest.GroupDefinition{{
		Group:    gv.Group,
		Versions: []manifest.VersionDefinition{{Name: gv.Version, Served: true}},
		Kinds: map[string]manifest.KindDefinition{"Widget": {
			Resource: "widgets", Versions: map[string]manifest.VersionedKindDefinition{gv.Version: {}},
		}},
	}}
	served := map[schema.GroupVersion]bool{gv: true}
	assert.Nil(t, BuildForServedGroups(groups, served, false, nil, fakeStore{}))
	assert.Nil(t, BuildForServedGroups(groups, served, true, nil, nil))
}
