package compat

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestVersionManifestMissing(t *testing.T) {
	users := schema.GroupResource{Group: "iam.grafana.app", Resource: "users"}
	teams := schema.GroupResource{Group: "iam.grafana.app", Resource: "teams"}
	served := func(versions ...string) Resource { return Resource{Kind: "Kind", Versions: versions} }

	m := &VersionManifest{versions: map[string][]string{}}
	m.Record(users, "v0alpha1", "v0alpha1")
	m.Record(teams, "v0alpha1", "v0beta1")

	for _, tc := range []struct {
		name   string
		served map[schema.GroupResource]Resource
		want   []string
	}{
		{"every recorded version is still served", map[schema.GroupResource]Resource{users: served("v0beta1", "v0alpha1"), teams: served("v0beta1", "v0alpha1")}, nil},
		{"a version was replaced by a new preferred one", map[schema.GroupResource]Resource{users: served("v0beta1"), teams: served("v0beta1", "v0alpha1")}, []string{"users.iam.grafana.app: v0alpha1"}},
		{"a version was removed", map[schema.GroupResource]Resource{users: served("v0alpha1"), teams: served("v0alpha1")}, []string{"teams.iam.grafana.app: v0beta1"}},
		{"a resource is gone", map[schema.GroupResource]Resource{users: served("v0alpha1")}, []string{"teams.iam.grafana.app: v0alpha1", "teams.iam.grafana.app: v0beta1"}},
		{"a version was added", map[schema.GroupResource]Resource{users: served("v1", "v0alpha1"), teams: served("v1", "v0beta1", "v0alpha1")}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, m.Missing(tc.served))
		})
	}
}

func TestVersionManifestRecordsEachVersionOnce(t *testing.T) {
	users := schema.GroupResource{Group: "iam.grafana.app", Resource: "users"}
	m := &VersionManifest{versions: map[string][]string{}}
	m.Record(users, "v0alpha1")
	m.Record(users, "v0beta1", "v0alpha1")
	require.Equal(t, []string{"v0alpha1", "v0beta1"}, m.versions[users.String()])
}

func TestVersionManifestSurvivesThePhases(t *testing.T) {
	t.Setenv(EnvDir, t.TempDir())
	users := schema.GroupResource{Group: "iam.grafana.app", Resource: "users"}
	teams := schema.GroupResource{Group: "iam.grafana.app", Resource: "teams"}

	setup := OpenVersionManifest(t, "suite")
	require.Empty(t, setup.Missing(nil), "a manifest that was not written yet is empty")
	setup.Record(users, "v0alpha1")
	setup.Save(t)

	update := OpenVersionManifest(t, "suite")
	update.Record(teams, "v0beta1")
	update.Save(t)

	verify := OpenVersionManifest(t, "suite")
	require.Equal(t, []string{"teams.iam.grafana.app: v0beta1", "users.iam.grafana.app: v0alpha1"}, verify.Missing(map[schema.GroupResource]Resource{}))
	require.Empty(t, OpenVersionManifest(t, "another").Missing(nil), "manifests of other suites are separate")
}
