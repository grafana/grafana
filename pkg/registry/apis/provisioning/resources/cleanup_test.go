package resources

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	jsonpatch "gopkg.in/evanphx/json-patch.v4"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"

	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
)

func TestSortResourceListForRelease(t *testing.T) {
	testCases := []struct {
		name     string
		input    provisioning.ResourceList
		expected provisioning.ResourceList
	}{
		{
			name: "Top-down by depth, folders before resources at same depth",
			input: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "dashboard.grafana.app", Path: "dashboard1.json"},
					{Group: "folder.grafana.app", Path: "folder1"},
					{Group: "folder.grafana.app", Path: "folder1/subfolder1/subfolder2", Folder: "subfolder1"},
					{Group: "dashboard.grafana.app", Path: "folder1/dashboard2.json"},
					{Group: "folder.grafana.app", Path: "folder2"},
					{Group: "folder.grafana.app", Path: "folder1/subfolder1", Folder: "folder1"},
				},
			},
			expected: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "folder.grafana.app", Path: "folder1"},
					{Group: "folder.grafana.app", Path: "folder2"},
					{Group: "dashboard.grafana.app", Path: "dashboard1.json"},
					{Group: "folder.grafana.app", Path: "folder1/subfolder1", Folder: "folder1"},
					{Group: "dashboard.grafana.app", Path: "folder1/dashboard2.json"},
					{Group: "folder.grafana.app", Path: "folder1/subfolder1/subfolder2", Folder: "subfolder1"},
				},
			},
		},
		{
			name: "Root folders come before nested folders",
			input: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "folder.grafana.app", Path: "folder2/subfolder1", Folder: "folder2"},
					{Group: "folder.grafana.app", Path: "folder1"},
					{Group: "folder.grafana.app", Path: "folder2", Folder: "folder1"},
					{Group: "folder.grafana.app", Path: "folder3", Folder: "folder1"},
				},
			},
			expected: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "folder.grafana.app", Path: "folder1"},
					{Group: "folder.grafana.app", Path: "folder2", Folder: "folder1"},
					{Group: "folder.grafana.app", Path: "folder3", Folder: "folder1"},
					{Group: "folder.grafana.app", Path: "folder2/subfolder1", Folder: "folder2"},
				},
			},
		},
		{
			name: "Repository root folder comes before top-level folders that sort before it by name",
			input: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "dashboard.grafana.app", Name: "a-dash", Path: "dashboard.json", Folder: "repository-1"},
					{Group: "folder.grafana.app", Name: "b41c1881", Path: "folder1", Folder: "repository-1"},
					{Group: "folder.grafana.app", Name: "c-nested", Path: "folder1/sub/", Folder: "b41c1881"},
					{Group: "folder.grafana.app", Name: "d-slash", Path: "folder2/", Folder: "repository-1"},
					{Group: "folder.grafana.app", Name: "repository-1", Path: ""},
				},
			},
			expected: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "folder.grafana.app", Name: "repository-1", Path: ""},
					{Group: "folder.grafana.app", Name: "b41c1881", Path: "folder1", Folder: "repository-1"},
					{Group: "folder.grafana.app", Name: "d-slash", Path: "folder2/", Folder: "repository-1"},
					{Group: "dashboard.grafana.app", Name: "a-dash", Path: "dashboard.json", Folder: "repository-1"},
					{Group: "folder.grafana.app", Name: "c-nested", Path: "folder1/sub/", Folder: "b41c1881"},
				},
			},
		},
		{
			name: "Only non-folder items preserves relative order",
			input: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "dashboard.grafana.app", Path: "b.json"},
					{Group: "dashboard.grafana.app", Path: "a.json"},
				},
			},
			expected: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "dashboard.grafana.app", Path: "b.json"},
					{Group: "dashboard.grafana.app", Path: "a.json"},
				},
			},
		},
		{
			name:     "Empty list",
			input:    provisioning.ResourceList{Items: []provisioning.ResourceListItem{}},
			expected: provisioning.ResourceList{Items: []provisioning.ResourceListItem{}},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			SortResourceListForRelease(&tc.input)
			assert.Equal(t, tc.expected, tc.input)
		})
	}
}

func TestSortResourceListForDeletion(t *testing.T) {
	testCases := []struct {
		name     string
		input    provisioning.ResourceList
		expected provisioning.ResourceList
	}{
		{
			name: "Non-folder items first, folders sorted by depth",
			input: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "dashboard.grafana.app", Path: "dashboard1.json"},
					{Group: "folder.grafana.app", Path: "folder1"},
					{Group: "folder.grafana.app", Path: "folder1/subfolder1/subfolder2", Folder: "subfolder1"},
					{Group: "dashboard.grafana.app", Path: "dashboard2.json"},
					{Group: "folder.grafana.app", Path: "folder2"},
					{Group: "folder.grafana.app", Path: "folder1/subfolder1", Folder: "folder1"},
				},
			},
			expected: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "dashboard.grafana.app", Path: "dashboard1.json"},
					{Group: "dashboard.grafana.app", Path: "dashboard2.json"},
					{Group: "folder.grafana.app", Path: "folder1/subfolder1/subfolder2", Folder: "subfolder1"},
					{Group: "folder.grafana.app", Path: "folder1/subfolder1", Folder: "folder1"},
					{Group: "folder.grafana.app", Path: "folder1"},
					{Group: "folder.grafana.app", Path: "folder2"},
				},
			},
		},
		{
			name: "Folders without parent should be last",
			input: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "folder.grafana.app", Path: "folder1"},
					{Group: "folder.grafana.app", Path: "folder2", Folder: "folder1"},
					{Group: "folder.grafana.app", Path: "folder2/subfolder1", Folder: "folder2"},
					{Group: "folder.grafana.app", Path: "folder3", Folder: "folder1"},
				},
			},
			expected: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "folder.grafana.app", Path: "folder2/subfolder1", Folder: "folder2"},
					{Group: "folder.grafana.app", Path: "folder2", Folder: "folder1"},
					{Group: "folder.grafana.app", Path: "folder3", Folder: "folder1"},
					{Group: "folder.grafana.app", Path: "folder1"},
				},
			},
		},
		{
			name: "Empty list",
			input: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{},
			},
			expected: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{},
			},
		},
		{
			name: "Single item unchanged",
			input: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "dashboard.grafana.app", Path: "d.json"},
				},
			},
			expected: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "dashboard.grafana.app", Path: "d.json"},
				},
			},
		},
		{
			name: "Only non-folder items remain in original order",
			input: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "dashboard.grafana.app", Path: "b.json"},
					{Group: "alerting.grafana.app", Path: "alert1.json"},
					{Group: "dashboard.grafana.app", Path: "a.json"},
				},
			},
			expected: provisioning.ResourceList{
				Items: []provisioning.ResourceListItem{
					{Group: "dashboard.grafana.app", Path: "b.json"},
					{Group: "alerting.grafana.app", Path: "alert1.json"},
					{Group: "dashboard.grafana.app", Path: "a.json"},
				},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			SortResourceListForDeletion(&tc.input)
			assert.Equal(t, tc.expected, tc.input)
		})
	}
}

func TestSplitItems(t *testing.T) {
	items := &provisioning.ResourceList{
		Items: []provisioning.ResourceListItem{
			{Name: "dash-1", Group: "dashboard.grafana.app", Resource: "dashboards"},
			{Name: "folder-1", Group: "folder.grafana.app", Resource: "folders"},
			{Name: "dash-2", Group: "dashboard.grafana.app", Resource: "dashboards"},
			{Name: "folder-2", Group: "folder.grafana.app", Resource: "folders"},
			{Name: "alert-1", Group: "alerting.grafana.app", Resource: "rules"},
		},
	}

	folderItems, resourceItems := SplitItems(items)

	require.Len(t, folderItems, 2)
	assert.Equal(t, "folder-1", folderItems[0].Name)
	assert.Equal(t, "folder-2", folderItems[1].Name)

	require.Len(t, resourceItems, 3)
	assert.Equal(t, "dash-1", resourceItems[0].Name)
	assert.Equal(t, "dash-2", resourceItems[1].Name)
	assert.Equal(t, "alert-1", resourceItems[2].Name)
}

func TestSplitItems_Empty(t *testing.T) {
	items := &provisioning.ResourceList{}
	folderItems, resourceItems := SplitItems(items)
	assert.Empty(t, folderItems)
	assert.Empty(t, resourceItems)
}

func TestSplitItems_AllFolders(t *testing.T) {
	items := &provisioning.ResourceList{
		Items: []provisioning.ResourceListItem{
			{Name: "folder-1", Group: "folder.grafana.app", Resource: "folders"},
			{Name: "folder-2", Group: "folder.grafana.app", Resource: "folders"},
		},
	}
	folderItems, resourceItems := SplitItems(items)
	require.Len(t, folderItems, 2)
	assert.Empty(t, resourceItems)
}

func TestSplitItems_NoFolders(t *testing.T) {
	items := &provisioning.ResourceList{
		Items: []provisioning.ResourceListItem{
			{Name: "dash-1", Group: "dashboard.grafana.app", Resource: "dashboards"},
		},
	}
	folderItems, resourceItems := SplitItems(items)
	assert.Empty(t, folderItems)
	require.Len(t, resourceItems, 1)
}

// The storage layer only allows an orphan release when the write clears both annotations: managerKind and managerId
// This test confirms both are cleared during cleanup, and that a second release changes nothing.
func TestGetReleasePatchClearsManagerAnnotations(t *testing.T) {
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "dashboard.grafana.app/v1beta1",
		"kind":       "Dashboard",
		"metadata":   map[string]any{"name": "dash-1", "namespace": "default"},
	}}
	meta, err := utils.MetaAccessor(obj)
	require.NoError(t, err)
	meta.SetManagerProperties(utils.ManagerProperties{Kind: utils.ManagerKindRepo, Identity: "my-repo"})
	meta.SetSourceProperties(utils.SourceProperties{Path: "dashboards/d.json", Checksum: "abc"})
	_, managed := meta.GetManagerProperties()
	require.True(t, managed)

	patch, err := GetReleasePatch()
	require.NoError(t, err)
	original, err := json.Marshal(obj.Object)
	require.NoError(t, err)

	released, err := jsonpatch.MergePatch(original, patch)
	require.NoError(t, err)
	releasedAgain, err := jsonpatch.MergePatch(released, patch)
	require.NoError(t, err, "a second release must not fail")
	require.JSONEq(t, string(released), string(releasedAgain))

	got := &unstructured.Unstructured{}
	require.NoError(t, json.Unmarshal(released, &got.Object))
	for _, key := range []string{
		utils.AnnoKeyManagerKind, utils.AnnoKeyManagerIdentity, utils.AnnoKeySourcePath, utils.AnnoKeySourceChecksum,
	} {
		assert.NotContains(t, got.GetAnnotations(), key)
	}
	releasedMeta, err := utils.MetaAccessor(got)
	require.NoError(t, err)
	_, managed = releasedMeta.GetManagerProperties()
	assert.False(t, managed)
}

func TestReleaseResource(t *testing.T) {
	gvr := schema.GroupVersionResource{Group: "dashboard.grafana.app", Version: "v1beta1", Resource: "dashboards"}

	newDashboard := func(annotations map[string]any) *unstructured.Unstructured {
		meta := map[string]any{"name": "d1", "namespace": "default"}
		if annotations != nil {
			meta["annotations"] = annotations
		}
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "dashboard.grafana.app/v1beta1",
			"kind":       "Dashboard",
			"metadata":   meta,
		}}
	}
	newClient := func(objs ...runtime.Object) dynamic.ResourceInterface {
		fakeClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
			runtime.NewScheme(), map[schema.GroupVersionResource]string{gvr: "DashboardList"}, objs...,
		)
		return fakeClient.Resource(gvr).Namespace("default")
	}

	tests := []struct {
		name        string
		annotations map[string]any
		expected    map[string]string
	}{
		{
			name: "removes all ownership annotations",
			annotations: map[string]any{
				utils.AnnoKeyManagerKind:     "repo",
				utils.AnnoKeyManagerIdentity: "my-repo",
				utils.AnnoKeySourcePath:      "dash.json",
				utils.AnnoKeySourceChecksum:  "abc",
				"unrelated":                  "kept",
			},
			expected: map[string]string{"unrelated": "kept"},
		},
		{
			name: "removes the annotations that are left when others are already gone",
			annotations: map[string]any{
				utils.AnnoKeyManagerKind: "repo",
				utils.AnnoKeySourcePath:  "dash.json",
				"unrelated":              "kept",
			},
			expected: map[string]string{"unrelated": "kept"},
		},
		{
			name:        "resource is already released",
			annotations: map[string]any{"unrelated": "kept"},
			expected:    map[string]string{"unrelated": "kept"},
		},
		{
			name:     "resource has no annotations",
			expected: map[string]string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newClient(newDashboard(tt.annotations))

			require.NoError(t, ReleaseResource(t.Context(), client, "d1"))
			require.NoError(t, ReleaseResource(t.Context(), client, "d1"), "a second release must not fail")

			got, err := client.Get(t.Context(), "d1", metav1.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, tt.expected, got.GetAnnotations())
		})
	}

	t.Run("returns not found when the resource is gone", func(t *testing.T) {
		err := ReleaseResource(t.Context(), newClient(), "d1")
		require.True(t, apierrors.IsNotFound(err), "callers keep their not found handling, got: %v", err)
	})
}
