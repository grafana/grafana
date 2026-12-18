package resources

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

func TestOmitAnnotationFromFile(t *testing.T) {
	omitted := []string{
		utils.AnnoKeyCreatedBy,
		utils.AnnoKeyUpdatedBy,
		utils.AnnoKeyUpdatedTimestamp,
		utils.AnnoKeyFolder,
		utils.AnnoKeyBlob,
		utils.AnnoKeyMessage,
		utils.AnnoKeyManagerKind,
		utils.AnnoKeyManagerIdentity,
		utils.AnnoKeyManagerAllowsEdits,
		utils.AnnoKeyManagerSuspended,
		utils.AnnoKeySourcePath,
		utils.AnnoKeySourceChecksum,
		utils.AnnoKeySourceTimestamp,
		utils.AnnoKeyKubectlLastAppliedConfig,
		"grafana.app/repoPath",      // legacy source key
		"grafana.app/folderTitle",   // frontend shim
		"grafana.app/saved-from-ui", // frontend audit stamp
		"grafana.com/updatedBy",     // app-sdk common metadata
		"alerting.grafana.app/x",
		"cloud.grafana.com/x",
		"GRAFANA.APP/x",
		"grafana.app/a/b",
		"grafana.app.thisShouldBeIgnored",
		"grafana.app/alsoThisOne",
		"grafana.app",
		"grafana.app.user.example/foo",
		"notgrafana.app/x",
		"example.com/grafana.app",
		"grafana.app/usecrossdashboardvariables", // the allowlist is an exact match
	}
	for _, key := range omitted {
		t.Run(key, func(t *testing.T) {
			require.True(t, omitAnnotationFromFile(key))
		})
	}

	user := []string{
		AnnoKeyUseCrossDashboardVariables,
		utils.AnnoKeyGrantPermissions,
		"team",
		"/foo",
		"",
		"example.com/owner",
		"kubernetes.io/change-cause",
		"k8s.io/x",
	}
	for _, key := range user {
		t.Run("user "+key, func(t *testing.T) {
			require.False(t, omitAnnotationFromFile(key))
		})
	}
}

func TestUserAnnotationsUnderGrafanaDomain(t *testing.T) {
	require.NotEmpty(t, userAnnotationsUnderGrafanaDomain)
	for key := range userAnnotationsUnderGrafanaDomain {
		t.Run(key, func(t *testing.T) {
			require.Contains(t, key, "grafana.app", "only grafana.app keys need an exception")
			require.False(t, omitAnnotationFromFile(key))

			obj := map[string]any{"metadata": map[string]any{"annotations": map[string]any{key: "value"}}}
			annotations, dropped := annotationsForGrafana("dash.json", obj)
			require.Zero(t, dropped)
			require.Equal(t, map[string]string{key: "value"}, annotations)
		})
	}
}

func TestInvalidAnnotationsError(t *testing.T) {
	require.EqualError(t, &InvalidAnnotationsError{count: 1},
		"Git Sync ignores 1 annotation whose value is not a string. Quote its value in the file to keep it.")
	require.EqualError(t, &InvalidAnnotationsError{count: 2},
		"Git Sync ignores 2 annotations whose values are not strings. Quote their values in the file to keep them.")
}

func TestAnnotationsForGrafana(t *testing.T) {
	obj := map[string]any{"metadata": map[string]any{"annotations": map[string]any{
		"example.com/owner":                   "team-a",
		"example.com/empty":                   nil,
		AnnoKeyUseCrossDashboardVariables:     `{"global":"all"}`,
		"example.com/flag":                    true,
		"example.com/count":                   int64(3),
		"example.com/ratio":                   1.5,
		"example.com/map":                     map[string]any{"global": "all"},
		"example.com/list":                    []any{"a"},
		utils.AnnoKeyManagerKind:              "plugin",
		"grafana.app/enabled":                 true, // ignored for its key, so not reported
		"grafana.com/updatedBy":               "x",
		utils.AnnoKeyKubectlLastAppliedConfig: "{}",
	}}}

	before := len(rawAnnotations(obj))

	annotations, dropped := annotationsForGrafana("dash.json", obj)
	require.Equal(t, 5, dropped, "count, flag, list, map and ratio")
	require.Equal(t, map[string]string{
		"example.com/owner":               "team-a",
		"example.com/empty":               "",
		AnnoKeyUseCrossDashboardVariables: `{"global":"all"}`,
	}, annotations)
	require.Len(t, rawAnnotations(obj), before, "the object is left unchanged")

	annotations, dropped = annotationsForGrafana("dash.json", map[string]any{"metadata": map[string]any{"name": "dash"}})
	require.Empty(t, annotations)
	require.Zero(t, dropped)

	annotations, dropped = annotationsForGrafana("team/_folder.json", obj)
	require.Nil(t, annotations, "folder manifests hold no annotations")
	require.Zero(t, dropped, "so nothing is reported for them")

	t.Run("keeps the write inputs for the Grafana write", func(t *testing.T) {
		obj := map[string]any{"metadata": map[string]any{"annotations": map[string]any{
			utils.AnnoKeyMessage:          "Save from API",
			utils.AnnoKeyGrantPermissions: utils.AnnoGrantPermissionsDefault,
			utils.AnnoKeyCreatedBy:        "user:1",
		}}}
		annotations, dropped := annotationsForGrafana("dash.json", obj)
		require.Zero(t, dropped)
		require.Equal(t, map[string]string{
			utils.AnnoKeyMessage:          "Save from API",
			utils.AnnoKeyGrantPermissions: utils.AnnoGrantPermissionsDefault,
		}, annotations)
	})

	t.Run("reports a permissions request that is not a string", func(t *testing.T) {
		obj := map[string]any{"metadata": map[string]any{"annotations": map[string]any{
			utils.AnnoKeyGrantPermissions: true,
		}}}
		annotations, dropped := annotationsForGrafana("dash.json", obj)
		require.Equal(t, 1, dropped, "a user annotation, so it is reported like the others")
		require.Empty(t, annotations)
	})
}

func TestAnnotationsForFile(t *testing.T) {
	obj := map[string]any{"apiVersion": "dashboard.grafana.app/v1", "kind": "Dashboard", "metadata": map[string]any{"annotations": map[string]any{
		"example.com/owner":               "team-a",
		"example.com/empty":               nil,
		AnnoKeyUseCrossDashboardVariables: `{"global":"all"}`,
		"example.com/flag":                true,
		utils.AnnoKeyMessage:              "Save from API",
		utils.AnnoKeyGrantPermissions:     utils.AnnoGrantPermissionsDefault,
		utils.AnnoKeyCreatedBy:            "user:1",
	}}}
	before := len(rawAnnotations(obj))

	require.Equal(t, map[string]string{
		"example.com/owner":               "team-a",
		"example.com/empty":               "",
		AnnoKeyUseCrossDashboardVariables: `{"global":"all"}`,
		utils.AnnoKeyGrantPermissions:     utils.AnnoGrantPermissionsDefault,
	}, annotationsForFile("dash.json", obj), "the message and Grafana metadata never reach the file")
	require.Len(t, rawAnnotations(obj), before, "the object is left unchanged")
	require.Empty(t, annotationsForFile("dash.json", map[string]any{"metadata": map[string]any{"name": "dash"}}))
	require.Nil(t, annotationsForFile("team/_folder.json", obj), "folder manifests hold no annotations")

	// Storage ignores the request on update, so a file must not keep one the next create rejects.
	for _, tt := range []struct {
		name, apiVersion, kind, value string
	}{
		{name: "a kind without default permissions", apiVersion: "dashboard.grafana.app/v0alpha1", kind: "LibraryPanel", value: utils.AnnoGrantPermissionsDefault},
		{name: "a value other than default", apiVersion: "dashboard.grafana.app/v1", kind: "Dashboard", value: "admin"},
	} {
		t.Run("leaves out the permissions request of "+tt.name, func(t *testing.T) {
			obj := map[string]any{"apiVersion": tt.apiVersion, "kind": tt.kind, "metadata": map[string]any{"annotations": map[string]any{
				"example.com/owner":           "team-a",
				utils.AnnoKeyGrantPermissions: tt.value,
			}}}
			require.Equal(t, map[string]string{"example.com/owner": "team-a"}, annotationsForFile("panel.json", obj))
		})
	}
}

func TestHasRemovedAnnotations(t *testing.T) {
	withAnnotations := func(annotations map[string]any) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{"metadata": map[string]any{"name": "x", "annotations": annotations}}}
	}
	kept := withAnnotations(map[string]any{"example.com/kept": "v"})
	for _, tt := range []struct {
		name     string
		path     string
		original map[string]any
		want     bool
	}{
		{name: "user annotation removed from a dashboard", path: "dash.json", original: map[string]any{"example.com/owner": "team-a"}},
		{name: "Grafana-owned annotation removed from a dashboard", path: "dash.json", original: map[string]any{"grafana.app/createdBy": "user:1"}, want: true},
		{name: "user annotation removed from a folder manifest", path: "team/_folder.json", original: map[string]any{"example.com/owner": "team-a"}, want: true},
		{name: "folder manifest keeps a non-string annotation", path: "team/_folder.json", original: map[string]any{"example.com/kept": true}},
		{name: "nothing removed", path: "team/_folder.json", original: map[string]any{"example.com/kept": "v"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, HasRemovedAnnotations(tt.path, withAnnotations(tt.original), kept))
		})
	}
}

func TestKeepGrantPermissions(t *testing.T) {
	withAnnotations := func(annotations map[string]any) *unstructured.Unstructured {
		obj := map[string]any{"apiVersion": "dashboard.grafana.app/v1", "kind": "Dashboard", "metadata": map[string]any{"name": "dash"}}
		if annotations != nil {
			obj["metadata"].(map[string]any)["annotations"] = annotations
		}
		return &unstructured.Unstructured{Object: obj}
	}

	for _, tt := range []struct {
		name      string
		committed map[string]any
		updated   map[string]any
		want      map[string]string
	}{
		{
			name:      "an update that leaves the request out keeps the committed one",
			committed: map[string]any{utils.AnnoKeyGrantPermissions: utils.AnnoGrantPermissionsDefault},
			updated:   map[string]any{"example.com/owner": "team-a"},
			want:      map[string]string{"example.com/owner": "team-a", utils.AnnoKeyGrantPermissions: utils.AnnoGrantPermissionsDefault},
		},
		{
			name:      "an update without annotations keeps the committed request",
			committed: map[string]any{utils.AnnoKeyGrantPermissions: utils.AnnoGrantPermissionsDefault},
			want:      map[string]string{utils.AnnoKeyGrantPermissions: utils.AnnoGrantPermissionsDefault},
		},
		{
			name:      "an update that sends its own value keeps it",
			committed: map[string]any{utils.AnnoKeyGrantPermissions: utils.AnnoGrantPermissionsDefault},
			updated:   map[string]any{utils.AnnoKeyGrantPermissions: ""},
			want:      map[string]string{utils.AnnoKeyGrantPermissions: ""},
		},
		{
			name:    "nothing committed, nothing kept",
			updated: map[string]any{"example.com/owner": "team-a"},
			want:    map[string]string{"example.com/owner": "team-a"},
		},
		{
			name:      "a committed value that is not a string is not kept",
			committed: map[string]any{utils.AnnoKeyGrantPermissions: true},
		},
		{
			name:      "a committed value other than default is not kept",
			committed: map[string]any{utils.AnnoKeyGrantPermissions: "admin"},
			updated:   map[string]any{"example.com/owner": "team-a"},
			want:      map[string]string{"example.com/owner": "team-a"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			updated := withAnnotations(tt.updated)
			keepGrantPermissions(withAnnotations(tt.committed), updated)
			if tt.want == nil {
				require.Empty(t, updated.GetAnnotations())
				return
			}
			require.Equal(t, tt.want, updated.GetAnnotations())
		})
	}

	t.Run("another resource at the path does not inherit the request", func(t *testing.T) {
		committed := withAnnotations(map[string]any{utils.AnnoKeyGrantPermissions: utils.AnnoGrantPermissionsDefault})
		updated := withAnnotations(map[string]any{"example.com/owner": "team-a"})
		updated.SetName("other-dash")
		keepGrantPermissions(committed, updated)
		require.Equal(t, map[string]string{"example.com/owner": "team-a"}, updated.GetAnnotations())
	})
}
