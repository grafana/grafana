package export

import (
	"context"
	"fmt"
	"testing"
	"time"

	mock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/dynamic"

	dashv0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	dashv1beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1beta1"
	provisioningV0 "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
)

// mockGetByName is a dynamic.ResourceInterface stub that returns items from a
// name-indexed map. Names not present trigger apierrors.NewNotFound so callers
// can exercise the not-found branch in ExportSpecificResources.
type mockGetByName struct {
	dynamic.ResourceInterface
	items map[string]*unstructured.Unstructured
	// getErr overrides the per-name response with a specific error (e.g., a
	// non-NotFound API error) when set.
	getErr map[string]error
}

func (m *mockGetByName) Get(_ context.Context, name string, _ metav1.GetOptions, _ ...string) (*unstructured.Unstructured, error) {
	if err, ok := m.getErr[name]; ok {
		return nil, err
	}
	if item, ok := m.items[name]; ok {
		return item, nil
	}
	return nil, apierrors.NewNotFound(schema.GroupResource{
		Group:    resources.DashboardResource.Group,
		Resource: resources.DashboardResource.Resource,
	}, name)
}

// emptyFolderClient returns a folder client with no folders. It is used by the
// tests whose resources live at the root, where ExportSpecificResources never
// needs to resolve a folder ancestry.
func emptyFolderClient() *mockGetByName {
	return &mockGetByName{items: map[string]*unstructured.Unstructured{}}
}

func managedDashboardObject(name, managerID string) *unstructured.Unstructured {
	return &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": resources.DashboardResource.GroupVersion().String(),
			"kind":       "Dashboard",
			"metadata": map[string]any{
				"name": name,
				"annotations": map[string]any{
					// annotation keys used by utils.MetaAccessor().GetManagerProperties()
					"grafana.app/managedBy": "repo",
					"grafana.app/managerId": managerID,
				},
			},
		},
	}
}

func dashboardObject(name string) *unstructured.Unstructured {
	obj := createDashboardObject(name)
	return &obj
}

// dashboardInFolder returns a dashboard whose parent folder annotation points at
// folderUID, exercising the folder-ancestry export path.
func dashboardInFolder(name, folderUID string) *unstructured.Unstructured {
	obj := dashboardObject(name)
	meta := obj.Object["metadata"].(map[string]any)
	meta["annotations"] = map[string]any{"grafana.app/folder": folderUID}
	return obj
}

// folderObject returns a folder with the given parent (pass "" for a root
// folder). The spec title doubles as the path segment when the tree derives the
// folder path from its ancestors.
func folderObject(name, parentUID string) *unstructured.Unstructured {
	metadata := map[string]any{"name": name}
	if parentUID != "" {
		metadata["annotations"] = map[string]any{"grafana.app/folder": parentUID}
	}
	return &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": resources.FolderResource.GroupVersion().String(),
			"kind":       "Folder",
			"metadata":   metadata,
			"spec":       map[string]any{"title": name},
		},
	}
}

// mockListAndGet extends mockGetByName with a List that returns every item, so a
// test can exercise both the by-name path and the folder-expansion listing.
type mockListAndGet struct {
	mockGetByName
}

func (m *mockListAndGet) List(_ context.Context, _ metav1.ListOptions) (*unstructured.UnstructuredList, error) {
	list := &unstructured.UnstructuredList{}
	for _, item := range m.items {
		list.Items = append(list.Items, *item)
	}
	return list, nil
}

func dashboardGVK() schema.GroupVersionKind {
	return schema.GroupVersionKind{
		Group: resources.DashboardResource.Group,
		Kind:  "Dashboard",
	}
}

func folderGVK() schema.GroupVersionKind {
	return schema.GroupVersionKind{Group: resources.FolderResource.Group, Kind: resources.FolderKind.Kind}
}

func TestExportSpecificResources_Success(t *testing.T) {
	dashClient := &mockGetByName{items: map[string]*unstructured.Unstructured{
		"dash-1": dashboardObject("dash-1"),
		"dash-2": dashboardObject("dash-2"),
	}}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("ForKind", mock.Anything, dashboardGVK()).
		Return(dashClient, resources.DashboardResource, nil)

	repoResources := resources.NewMockRepositoryResources(t)
	writeOpts := resources.WriteOptions{Path: "grafana", Ref: "feature/branch"}
	repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
		return obj.GetName() == "dash-1"
	}), writeOpts).Return("dash-1.json", 0, nil)
	repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
		return obj.GetName() == "dash-2"
	}), writeOpts).Return("dash-2.json", 0, nil)

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, "start selective resource export").Return()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Name() == "dash-1" && r.Action() == repository.FileActionCreated
	})).Return()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Name() == "dash-2" && r.Action() == repository.FileActionCreated
	})).Return()
	progress.On("TooManyErrors").Return(nil).Times(2)

	options := provisioningV0.ExportJobOptions{
		Path:   "grafana",
		Branch: "feature/branch",
		Resources: []provisioningV0.ResourceRef{
			{Name: "dash-1", Kind: "Dashboard", Group: resources.DashboardResource.Group},
			{Name: "dash-2", Kind: "Dashboard", Group: resources.DashboardResource.Group},
		},
	}

	err := ExportSpecificResources(t.Context(), options, emptyFolderClient(), resourceClients, repoResources, progress, false)
	require.NoError(t, err)
}

func TestExportSpecificResources_ManagedDashboardError(t *testing.T) {
	dashClient := &mockGetByName{items: map[string]*unstructured.Unstructured{
		"managed-dash": managedDashboardObject("managed-dash", "other-repo"),
	}}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("ForKind", mock.Anything, dashboardGVK()).
		Return(dashClient, resources.DashboardResource, nil)

	repoResources := resources.NewMockRepositoryResources(t)

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, "start selective resource export").Return()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		// Caller named a dashboard that another manager already owns: the
		// export cannot fulfil the request, so the result must carry an error
		// (not a warning) so the job surfaces the failure. The action is NOT
		// Ignored because the recorder silently discards errors on ignored
		// results — we need this one to escalate the job state.
		return r.Name() == "managed-dash" &&
			r.Action() != repository.FileActionIgnored &&
			r.Error() != nil
	})).Return()
	progress.On("TooManyErrors").Return(nil).Once()

	options := provisioningV0.ExportJobOptions{
		Resources: []provisioningV0.ResourceRef{{Name: "managed-dash", Kind: "Dashboard", Group: resources.DashboardResource.Group}},
	}

	err := ExportSpecificResources(t.Context(), options, emptyFolderClient(), resourceClients, repoResources, progress, false)
	require.NoError(t, err)
	repoResources.AssertNotCalled(t, "WriteResourceFileFromObject", mock.Anything, mock.Anything, mock.Anything)
}

func TestExportSpecificResources_NotFoundRecordsError(t *testing.T) {
	dashClient := &mockGetByName{items: map[string]*unstructured.Unstructured{}}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("ForKind", mock.Anything, dashboardGVK()).
		Return(dashClient, resources.DashboardResource, nil)

	repoResources := resources.NewMockRepositoryResources(t)

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, "start selective resource export").Return()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		// Caller named a dashboard that does not exist: the export cannot
		// fulfil the request, so the job must surface an error rather than
		// silently drop the reference. The action is NOT Ignored because the
		// recorder silently discards errors on ignored results — we need
		// this one to escalate the job state.
		return r.Name() == "missing" && r.Action() != repository.FileActionIgnored && r.Error() != nil
	})).Return()
	progress.On("TooManyErrors").Return(nil).Once()

	options := provisioningV0.ExportJobOptions{
		Resources: []provisioningV0.ResourceRef{{Name: "missing", Kind: "Dashboard", Group: resources.DashboardResource.Group}},
	}

	err := ExportSpecificResources(t.Context(), options, emptyFolderClient(), resourceClients, repoResources, progress, false)
	require.NoError(t, err)
	repoResources.AssertNotCalled(t, "WriteResourceFileFromObject", mock.Anything, mock.Anything, mock.Anything)
}

func TestExportSpecificResources_GetErrorRecordsError(t *testing.T) {
	dashClient := &mockGetByName{
		items:  map[string]*unstructured.Unstructured{},
		getErr: map[string]error{"boom": fmt.Errorf("transport broke")},
	}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("ForKind", mock.Anything, dashboardGVK()).
		Return(dashClient, resources.DashboardResource, nil)

	repoResources := resources.NewMockRepositoryResources(t)

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, "start selective resource export").Return()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Name() == "boom" && r.Action() != repository.FileActionIgnored && r.Error() != nil
	})).Return()
	progress.On("TooManyErrors").Return(nil).Once()

	options := provisioningV0.ExportJobOptions{
		Resources: []provisioningV0.ResourceRef{{Name: "boom", Kind: "Dashboard", Group: resources.DashboardResource.Group}},
	}

	err := ExportSpecificResources(t.Context(), options, emptyFolderClient(), resourceClients, repoResources, progress, false)
	require.NoError(t, err)
}

func TestExportSpecificResources_NewUIDsSetsRandomName(t *testing.T) {
	dashClient := &mockGetByName{items: map[string]*unstructured.Unstructured{
		"original-uid": dashboardObject("original-uid"),
	}}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("ForKind", mock.Anything, dashboardGVK()).
		Return(dashClient, resources.DashboardResource, nil)

	var writtenName string
	repoResources := resources.NewMockRepositoryResources(t)
	repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
		writtenName = obj.GetName()
		return true
	}), mock.Anything).Return("generated.json", 0, nil)

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, mock.Anything).Return()
	progress.On("Record", mock.Anything, mock.Anything).Return()
	progress.On("TooManyErrors").Return(nil).Once()

	options := provisioningV0.ExportJobOptions{
		Resources: []provisioningV0.ResourceRef{{Name: "original-uid", Kind: "Dashboard", Group: resources.DashboardResource.Group}},
	}

	err := ExportSpecificResources(t.Context(), options, emptyFolderClient(), resourceClients, repoResources, progress, true)
	require.NoError(t, err)
	require.NotEmpty(t, writtenName)
	require.NotEqual(t, "original-uid", writtenName, "generateNewUIDs=true should have rewritten the object name")
}

// TestExportSpecificResources_FolderKindIsExported verifies that an explicitly
// named folder is written via the folder tree (with its full ancestry) rather
// than being skipped: "don't export folders unless they are passed" implies a
// passed folder is exported.
func TestExportSpecificResources_FolderKindIsExported(t *testing.T) {
	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("ForKind", mock.Anything, folderGVK()).
		Return(emptyFolderClient(), resources.FolderResource, nil)
	// No folder-scoped kind is configured, so the folder has no contents to expand.
	resourceClients.On("SupportedResources").Return([]resources.SupportedResource{})

	// child sits under parent. Only the named folder is written: its parent is not.
	folderClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"child":  folderObject("child", "parent"),
		"parent": folderObject("parent", ""),
	}}}

	repoResources := resources.NewMockRepositoryResources(t)
	repoResources.On("EnsureFolderTreeExists", mock.Anything, mock.MatchedBy(func(tree resources.FolderTree) bool {
		return tree.Count() == 1
	}), mock.MatchedBy(func(opts resources.EnsureFolderTreeExistsOptions) bool {
		require.Equal(t, "feature/branch", opts.Ref)
		require.Empty(t, opts.Path)
		require.NoError(t, opts.OnFolder(resources.Folder{ID: "child", Path: "child"}, true, time.Time{}, nil))
		return true
	})).Return(nil)

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, "start selective resource export").Return()
	progress.On("SetMessage", mock.Anything, "export folders for selected resources").Return()
	progress.On("SetMessage", mock.Anything, "export resources in selected folders").Return()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Name() == "child" && r.Action() == repository.FileActionCreated
	})).Return()
	progress.On("TooManyErrors").Return(nil)

	options := provisioningV0.ExportJobOptions{
		Branch:    "feature/branch",
		Resources: []provisioningV0.ResourceRef{{Name: "child", Kind: resources.FolderKind.Kind, Group: resources.FolderResource.Group}},
	}

	err := ExportSpecificResources(t.Context(), options, folderClient, resourceClients, repoResources, progress, false)
	require.NoError(t, err)
	repoResources.AssertNotCalled(t, "WriteResourceFileFromObject", mock.Anything, mock.Anything, mock.Anything)
}

// TestExportSpecificResources_GeneratesFolderForDashboard verifies the core
// fix: a dashboard whose folder was NOT named still has that folder (and its
// ancestry) generated from the folder API so the dashboard lands at its nested
// path, instead of dragging in the whole instance tree or failing to resolve.
func TestExportSpecificResources_GeneratesFolderForDashboard(t *testing.T) {
	dashClient := &mockGetByName{items: map[string]*unstructured.Unstructured{
		"dash-1": dashboardInFolder("dash-1", "child"),
	}}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("ForKind", mock.Anything, dashboardGVK()).
		Return(dashClient, resources.DashboardResource, nil)

	folderClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"child":  folderObject("child", "parent"),
		"parent": folderObject("parent", ""),
	}}}

	repoResources := resources.NewMockRepositoryResources(t)
	// Both ancestor folders are assembled into the tree before the dashboard is
	// written.
	repoResources.On("EnsureFolderTreeExists", mock.Anything, mock.MatchedBy(func(tree resources.FolderTree) bool {
		return tree.Count() == 2
	}), mock.MatchedBy(func(opts resources.EnsureFolderTreeExistsOptions) bool {
		require.Equal(t, "feature/branch", opts.Ref)
		require.Empty(t, opts.Path)
		require.NoError(t, opts.OnFolder(resources.Folder{ID: "parent", Path: "parent"}, true, time.Time{}, nil))
		require.NoError(t, opts.OnFolder(resources.Folder{ID: "child", Path: "parent/child"}, true, time.Time{}, nil))
		return true
	})).Return(nil)
	repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
		return obj.GetName() == "dash-1"
	}), mock.Anything).Return("parent/child/dash-1.json", 0, nil)

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, "start selective resource export").Return()
	progress.On("SetMessage", mock.Anything, "export folders for selected resources").Return()
	progress.On("Record", mock.Anything, mock.Anything).Return()
	progress.On("TooManyErrors").Return(nil)

	options := provisioningV0.ExportJobOptions{
		Branch:    "feature/branch",
		Resources: []provisioningV0.ResourceRef{{Name: "dash-1", Kind: "Dashboard", Group: resources.DashboardResource.Group}},
	}

	err := ExportSpecificResources(t.Context(), options, folderClient, resourceClients, repoResources, progress, false)
	require.NoError(t, err)
}

// TestExportSpecificResources_ManagedFolderAncestryIsSkipped verifies that a
// requested dashboard's parent folder is NOT written into this repository when
// it is already owned by another manager: writing it would let the target repo
// try to manage a folder it does not own. The dashboard is still written; the
// folder tree assembled for the export excludes the managed folder.
func TestExportSpecificResources_ManagedFolderAncestryIsSkipped(t *testing.T) {
	dashClient := &mockGetByName{items: map[string]*unstructured.Unstructured{
		"dash-1": dashboardInFolder("dash-1", "managed-folder"),
	}}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("ForKind", mock.Anything, dashboardGVK()).
		Return(dashClient, resources.DashboardResource, nil)

	// The parent folder is owned by another repository.
	managedFolder := folderObject("managed-folder", "")
	managedFolder.Object["metadata"].(map[string]any)["annotations"] = map[string]any{
		"grafana.app/managedBy": "repo",
		"grafana.app/managerId": "other-repo",
	}
	folderClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"managed-folder": managedFolder,
	}}}

	repoResources := resources.NewMockRepositoryResources(t)
	// The managed folder must not appear in the exported tree.
	repoResources.On("EnsureFolderTreeExists", mock.Anything, mock.MatchedBy(func(tree resources.FolderTree) bool {
		return tree.Count() == 0
	}), mock.MatchedBy(func(opts resources.EnsureFolderTreeExistsOptions) bool {
		return opts.Ref == "feature/branch" && opts.Path == ""
	})).Return(nil)
	repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
		return obj.GetName() == "dash-1"
	}), mock.Anything).Return("dash-1.json", 0, nil)

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, mock.Anything).Return()
	progress.On("Record", mock.Anything, mock.Anything).Return()
	progress.On("TooManyErrors").Return(nil)

	options := provisioningV0.ExportJobOptions{
		Branch:    "feature/branch",
		Resources: []provisioningV0.ResourceRef{{Name: "dash-1", Kind: "Dashboard", Group: resources.DashboardResource.Group}},
	}

	err := ExportSpecificResources(t.Context(), options, folderClient, resourceClients, repoResources, progress, false)
	require.NoError(t, err)
}

func TestExportSpecificResources_NonDashboardKindIsExported(t *testing.T) {
	// A supported non-dashboard, non-folder kind (here a Playlist) is resolved
	// against its own kind/group and exported through the shared write path,
	// without the dashboard conversion shim.
	playlistGVK := schema.GroupVersionKind{Group: "playlist.grafana.app", Kind: "Playlist"}
	playlistGVR := schema.GroupVersionResource{Group: "playlist.grafana.app", Version: "v0alpha1", Resource: "playlists"}

	playlist := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "playlist.grafana.app/v0alpha1",
			"kind":       "Playlist",
			"metadata":   map[string]any{"name": "playlist-1"},
		},
	}
	playlistClient := &mockGetByName{items: map[string]*unstructured.Unstructured{"playlist-1": playlist}}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("ForKind", mock.Anything, playlistGVK).
		Return(playlistClient, playlistGVR, nil)

	repoResources := resources.NewMockRepositoryResources(t)
	repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
		return obj.GetName() == "playlist-1" && obj.GetKind() == "Playlist"
	}), mock.Anything).Return("playlist-1.json", 0, nil)

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, "start selective resource export").Return()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Name() == "playlist-1" && r.Action() == repository.FileActionCreated && r.Error() == nil
	})).Return()
	progress.On("TooManyErrors").Return(nil).Once()

	options := provisioningV0.ExportJobOptions{
		Resources: []provisioningV0.ResourceRef{{Name: "playlist-1", Kind: "Playlist", Group: "playlist.grafana.app"}},
	}

	err := ExportSpecificResources(t.Context(), options, emptyFolderClient(), resourceClients, repoResources, progress, false)
	require.NoError(t, err)
}

func TestExportSpecificResources_UnresolvableKindRecordsError(t *testing.T) {
	// A kind that discovery cannot resolve (e.g. a typo or a disabled resource
	// that slipped past admission) fails the item so the job surfaces the bad
	// input rather than silently dropping it.
	unknownGVK := schema.GroupVersionKind{Group: "unknown.grafana.app", Kind: "Mystery"}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("ForKind", mock.Anything, unknownGVK).
		Return(nil, schema.GroupVersionResource{}, fmt.Errorf("no clients provider for group unknown.grafana.app"))

	repoResources := resources.NewMockRepositoryResources(t)

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, "start selective resource export").Return()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Name() == "mystery-1" && r.Action() != repository.FileActionIgnored && r.Error() != nil
	})).Return()
	progress.On("TooManyErrors").Return(nil).Once()

	options := provisioningV0.ExportJobOptions{
		Resources: []provisioningV0.ResourceRef{{Name: "mystery-1", Kind: "Mystery", Group: "unknown.grafana.app"}},
	}

	err := ExportSpecificResources(t.Context(), options, emptyFolderClient(), resourceClients, repoResources, progress, false)
	require.NoError(t, err)
	repoResources.AssertNotCalled(t, "WriteResourceFileFromObject", mock.Anything, mock.Anything, mock.Anything)
}

func expectFolderExport(repoResources *resources.MockRepositoryResources, count int) {
	repoResources.On("EnsureFolderTreeExists", mock.Anything, mock.MatchedBy(func(tree resources.FolderTree) bool {
		return tree.Count() == count
	}), mock.Anything).Return(nil)
}

func expectWrite(repoResources *resources.MockRepositoryResources, name string) {
	repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.MatchedBy(func(obj *unstructured.Unstructured) bool {
		return obj.GetName() == name
	}), mock.Anything).Return(name+".json", 0, nil).Once()
}

func folderRef(name string) provisioningV0.ResourceRef {
	return provisioningV0.ResourceRef{Name: name, Kind: resources.FolderKind.Kind, Group: resources.FolderResource.Group}
}

func dashboardRef(name string) provisioningV0.ResourceRef {
	return provisioningV0.ResourceRef{Name: name, Kind: "Dashboard", Group: resources.DashboardResource.Group}
}

// TestExportSpecificResources_FolderExportsItsWholeSubtree verifies that a
// folder reference stands for everything below it: the resources in the folder
// and in its subfolders at any depth are written, together with every folder in
// the subtree. Resources at the root and in unrelated folders are not.
func TestExportSpecificResources_FolderExportsItsWholeSubtree(t *testing.T) {
	dashClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"in-team":       dashboardInFolder("in-team", "team"),
		"in-child":      dashboardInFolder("in-child", "team-child"),
		"in-grandchild": dashboardInFolder("in-grandchild", "team-grandchild"),
		"in-other":      dashboardInFolder("in-other", "other"),
		"at-root":       dashboardObject("at-root"),
	}}}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("SupportedResources").Return(resources.SupportedProvisioningResources)
	resourceClients.On("ForKind", mock.Anything, folderGVK()).Return(emptyFolderClient(), resources.FolderResource, nil)
	resourceClients.On("ForKind", mock.Anything, dashboardGVK()).Return(dashClient, resources.DashboardResource, nil)

	folderClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"team":            folderObject("team", ""),
		"team-child":      folderObject("team-child", "team"),
		"team-grandchild": folderObject("team-grandchild", "team-child"),
		"other":           folderObject("other", ""),
	}}}

	repoResources := resources.NewMockRepositoryResources(t)
	expectFolderExport(repoResources, 3)
	expectWrite(repoResources, "in-team")
	expectWrite(repoResources, "in-child")
	expectWrite(repoResources, "in-grandchild")

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, mock.Anything).Return()
	progress.On("Record", mock.Anything, mock.Anything).Return()
	progress.On("TooManyErrors").Return(nil)

	options := provisioningV0.ExportJobOptions{Resources: []provisioningV0.ResourceRef{folderRef("team")}}

	err := ExportSpecificResources(t.Context(), options, folderClient, resourceClients, repoResources, progress, false)
	require.NoError(t, err)
	repoResources.AssertNumberOfCalls(t, "WriteResourceFileFromObject", 3)
}

// TestExportSpecificResources_FolderSkipsManagedSubfolders verifies that a
// subfolder owned by another manager is left out with everything below it, and
// that the job records a warning for it. Its unmanaged siblings are still
// exported.
func TestExportSpecificResources_FolderSkipsManagedSubfolders(t *testing.T) {
	dashClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"in-plain":         dashboardInFolder("in-plain", "plain-child"),
		"in-managed-child": dashboardInFolder("in-managed-child", "managed-child"),
		"in-below-managed": dashboardInFolder("in-below-managed", "below-managed"),
	}}}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("SupportedResources").Return(resources.SupportedProvisioningResources)
	resourceClients.On("ForKind", mock.Anything, folderGVK()).Return(emptyFolderClient(), resources.FolderResource, nil)
	resourceClients.On("ForKind", mock.Anything, dashboardGVK()).Return(dashClient, resources.DashboardResource, nil)

	managedChild := folderObject("managed-child", "team")
	managedChild.Object["metadata"].(map[string]any)["annotations"] = map[string]any{
		"grafana.app/folder":    "team",
		"grafana.app/managedBy": "repo",
		"grafana.app/managerId": "other-repo",
	}
	folderClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"team":          folderObject("team", ""),
		"plain-child":   folderObject("plain-child", "team"),
		"managed-child": managedChild,
		"below-managed": folderObject("below-managed", "managed-child"),
	}}}

	repoResources := resources.NewMockRepositoryResources(t)
	expectFolderExport(repoResources, 2)
	expectWrite(repoResources, "in-plain")

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, mock.Anything).Return()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Name() == "managed-child" && r.Action() == repository.FileActionIgnored && r.Error() == nil && r.Warning() != nil
	})).Return().Once()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Name() != "managed-child"
	})).Return()
	progress.On("TooManyErrors").Return(nil)

	options := provisioningV0.ExportJobOptions{Resources: []provisioningV0.ResourceRef{folderRef("team")}}

	err := ExportSpecificResources(t.Context(), options, folderClient, resourceClients, repoResources, progress, false)
	require.NoError(t, err)
	repoResources.AssertNumberOfCalls(t, "WriteResourceFileFromObject", 1)
}

// TestExportSpecificResources_ManagedNamedFolderIsNotExpanded verifies that a
// named folder owned by another manager is reported as an error and not
// expanded. Its subfolders and resources stay with the owner, while the other
// named folder is exported.
func TestExportSpecificResources_ManagedNamedFolderIsNotExpanded(t *testing.T) {
	dashClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"in-managed":       dashboardInFolder("in-managed", "managed-root"),
		"in-managed-child": dashboardInFolder("in-managed-child", "managed-root-child"),
		"in-other":         dashboardInFolder("in-other", "other"),
	}}}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("SupportedResources").Return(resources.SupportedProvisioningResources)
	resourceClients.On("ForKind", mock.Anything, folderGVK()).Return(emptyFolderClient(), resources.FolderResource, nil)
	resourceClients.On("ForKind", mock.Anything, dashboardGVK()).Return(dashClient, resources.DashboardResource, nil)

	managedRoot := folderObject("managed-root", "")
	managedRoot.Object["metadata"].(map[string]any)["annotations"] = map[string]any{
		"grafana.app/managedBy": "repo",
		"grafana.app/managerId": "other-repo",
	}
	folderClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"managed-root":       managedRoot,
		"managed-root-child": folderObject("managed-root-child", "managed-root"),
		"other":              folderObject("other", ""),
	}}}

	repoResources := resources.NewMockRepositoryResources(t)
	expectFolderExport(repoResources, 1)
	expectWrite(repoResources, "in-other")

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, mock.Anything).Return()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Name() == "managed-root" && r.Error() != nil
	})).Return().Once()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Name() != "managed-root"
	})).Return()
	progress.On("TooManyErrors").Return(nil)

	options := provisioningV0.ExportJobOptions{Resources: []provisioningV0.ResourceRef{folderRef("managed-root"), folderRef("other")}}

	err := ExportSpecificResources(t.Context(), options, folderClient, resourceClients, repoResources, progress, false)
	require.NoError(t, err)
	repoResources.AssertNumberOfCalls(t, "WriteResourceFileFromObject", 1)
}

// TestExportSpecificResources_FolderContentsSkipManagedQuietly verifies that a
// resource in the folder that another manager owns is skipped without an error:
// the caller named the folder, not that resource.
func TestExportSpecificResources_FolderContentsSkipManagedQuietly(t *testing.T) {
	managed := managedDashboardObject("managed", "other-repo")
	managed.Object["metadata"].(map[string]any)["annotations"].(map[string]any)["grafana.app/folder"] = "team"

	dashClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"plain":   dashboardInFolder("plain", "team"),
		"managed": managed,
	}}}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("SupportedResources").Return(resources.SupportedProvisioningResources)
	resourceClients.On("ForKind", mock.Anything, folderGVK()).Return(emptyFolderClient(), resources.FolderResource, nil)
	resourceClients.On("ForKind", mock.Anything, dashboardGVK()).Return(dashClient, resources.DashboardResource, nil)

	folderClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"team": folderObject("team", ""),
	}}}

	repoResources := resources.NewMockRepositoryResources(t)
	expectFolderExport(repoResources, 1)
	expectWrite(repoResources, "plain")

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, mock.Anything).Return()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Name() == "managed" && r.Action() == repository.FileActionIgnored && r.Error() == nil
	})).Return()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Name() != "managed"
	})).Return()
	progress.On("TooManyErrors").Return(nil)

	options := provisioningV0.ExportJobOptions{Resources: []provisioningV0.ResourceRef{folderRef("team")}}

	err := ExportSpecificResources(t.Context(), options, folderClient, resourceClients, repoResources, progress, false)
	require.NoError(t, err)
}

// TestExportSpecificResources_FolderAndContainedResourceAreWrittenOnce verifies
// that naming a resource and its folder together does not export the resource
// twice.
func TestExportSpecificResources_FolderAndContainedResourceAreWrittenOnce(t *testing.T) {
	dashClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"dash-1": dashboardInFolder("dash-1", "team"),
		"dash-2": dashboardInFolder("dash-2", "team"),
	}}}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("SupportedResources").Return(resources.SupportedProvisioningResources)
	resourceClients.On("ForKind", mock.Anything, folderGVK()).Return(emptyFolderClient(), resources.FolderResource, nil)
	resourceClients.On("ForKind", mock.Anything, dashboardGVK()).Return(dashClient, resources.DashboardResource, nil)

	folderClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"team": folderObject("team", ""),
	}}}

	repoResources := resources.NewMockRepositoryResources(t)
	expectFolderExport(repoResources, 1)
	expectWrite(repoResources, "dash-1")
	expectWrite(repoResources, "dash-2")

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, mock.Anything).Return()
	progress.On("Record", mock.Anything, mock.Anything).Return()
	progress.On("TooManyErrors").Return(nil)

	options := provisioningV0.ExportJobOptions{
		Resources: []provisioningV0.ResourceRef{dashboardRef("dash-1"), folderRef("team")},
	}

	err := ExportSpecificResources(t.Context(), options, folderClient, resourceClients, repoResources, progress, false)
	require.NoError(t, err)
	repoResources.AssertNumberOfCalls(t, "WriteResourceFileFromObject", 2)
}

// TestExportSpecificResources_RootFolderRefRecordsError verifies that a reference
// to the root folder is reported as an error and is not expanded, while the other
// named folder is exported.
func TestExportSpecificResources_RootFolderRefRecordsError(t *testing.T) {
	dashClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"in-other": dashboardInFolder("in-other", "other"),
		"in-team":  dashboardInFolder("in-team", "team"),
	}}}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("SupportedResources").Return(resources.SupportedProvisioningResources)
	resourceClients.On("ForKind", mock.Anything, folderGVK()).Return(emptyFolderClient(), resources.FolderResource, nil)
	resourceClients.On("ForKind", mock.Anything, dashboardGVK()).Return(dashClient, resources.DashboardResource, nil)

	folderClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"team":  folderObject("team", ""),
		"other": folderObject("other", ""),
	}}}

	repoResources := resources.NewMockRepositoryResources(t)
	expectFolderExport(repoResources, 1)
	expectWrite(repoResources, "in-other")

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, mock.Anything).Return()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Name() == "general" && r.Error() != nil
	})).Return().Once()
	progress.On("Record", mock.Anything, mock.MatchedBy(func(r jobs.JobResourceResult) bool {
		return r.Name() != "general"
	})).Return()
	progress.On("TooManyErrors").Return(nil)

	options := provisioningV0.ExportJobOptions{Resources: []provisioningV0.ResourceRef{folderRef("general"), folderRef("other")}}

	err := ExportSpecificResources(t.Context(), options, folderClient, resourceClients, repoResources, progress, false)
	require.NoError(t, err)
	repoResources.AssertNumberOfCalls(t, "WriteResourceFileFromObject", 1)
}

// TestExportSpecificResources_SameTitleNamedFoldersCollide verifies that two named
// folders with the same title fail with an error that names both UIDs. Each is
// written at the top of the repository, so they would share one path.
func TestExportSpecificResources_SameTitleNamedFoldersCollide(t *testing.T) {
	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("ForKind", mock.Anything, folderGVK()).Return(emptyFolderClient(), resources.FolderResource, nil)

	production := func(name, parent string) *unstructured.Unstructured {
		obj := folderObject(name, parent)
		obj.Object["spec"] = map[string]any{"title": "Production"}
		return obj
	}
	folderClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"team-a": folderObject("team-a", ""),
		"team-b": folderObject("team-b", ""),
		"prod-a": production("prod-a", "team-a"),
		"prod-b": production("prod-b", "team-b"),
	}}}

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, mock.Anything).Return()

	options := provisioningV0.ExportJobOptions{Resources: []provisioningV0.ResourceRef{folderRef("prod-a"), folderRef("prod-b")}}

	err := ExportSpecificResources(t.Context(), options, folderClient, resourceClients, resources.NewMockRepositoryResources(t), progress, false)
	require.ErrorContains(t, err, "prod-a")
	require.ErrorContains(t, err, "prod-b")
	require.ErrorContains(t, err, "top of the repository")
}

func captureFolderTree(repoResources *resources.MockRepositoryResources) func() resources.FolderTree {
	var captured resources.FolderTree
	repoResources.On("EnsureFolderTreeExists", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) { captured = args.Get(1).(resources.FolderTree) }).
		Return(nil)
	return func() resources.FolderTree { return captured }
}

// TestExportSpecificResources_FolderIsWrittenWithoutAncestors verifies that a
// named folder is written at the top of the repository. Its ancestors, their
// other contents and unrelated folders are not exported.
//
//	a
//	  in-a
//	  b          <- named
//	    c
//	      in-c
//	d
//	e
func TestExportSpecificResources_FolderIsWrittenWithoutAncestors(t *testing.T) {
	dashClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"in-a": dashboardInFolder("in-a", "a"),
		"in-c": dashboardInFolder("in-c", "c"),
	}}}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("SupportedResources").Return(resources.SupportedProvisioningResources)
	resourceClients.On("ForKind", mock.Anything, folderGVK()).Return(emptyFolderClient(), resources.FolderResource, nil)
	resourceClients.On("ForKind", mock.Anything, dashboardGVK()).Return(dashClient, resources.DashboardResource, nil)

	folderClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"a": folderObject("a", ""),
		"b": folderObject("b", "a"),
		"c": folderObject("c", "b"),
		"d": folderObject("d", ""),
		"e": folderObject("e", ""),
	}}}

	repoResources := resources.NewMockRepositoryResources(t)
	tree := captureFolderTree(repoResources)
	expectWrite(repoResources, "in-c")

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, mock.Anything).Return()
	progress.On("Record", mock.Anything, mock.Anything).Return()
	progress.On("TooManyErrors").Return(nil)

	options := provisioningV0.ExportJobOptions{Resources: []provisioningV0.ResourceRef{folderRef("b")}}

	err := ExportSpecificResources(t.Context(), options, folderClient, resourceClients, repoResources, progress, false)
	require.NoError(t, err)

	require.Equal(t, 2, tree().Count())
	for _, excluded := range []string{"a", "d", "e"} {
		_, found := tree().Get(excluded)
		require.False(t, found, "folder %q must not be exported", excluded)
	}
	b, ok := tree().DirPath("b", "")
	require.True(t, ok)
	require.Equal(t, "b", b.Path)
	c, ok := tree().DirPath("c", "")
	require.True(t, ok)
	require.Equal(t, "b/c", c.Path)
	repoResources.AssertNumberOfCalls(t, "WriteResourceFileFromObject", 1)
}

// TestExportSpecificResources_NestedNamedFolderKeepsItsParent verifies that when
// a named folder sits below another named folder, only the upper one is written
// at the top of the repository.
func TestExportSpecificResources_NestedNamedFolderKeepsItsParent(t *testing.T) {
	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("SupportedResources").Return(resources.SupportedProvisioningResources)
	resourceClients.On("ForKind", mock.Anything, folderGVK()).Return(emptyFolderClient(), resources.FolderResource, nil)
	resourceClients.On("ForKind", mock.Anything, dashboardGVK()).
		Return(&mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{}}}, resources.DashboardResource, nil)

	folderClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"top":    folderObject("top", "outer"),
		"outer":  folderObject("outer", ""),
		"middle": folderObject("middle", "top"),
		"leaf":   folderObject("leaf", "middle"),
	}}}

	repoResources := resources.NewMockRepositoryResources(t)
	tree := captureFolderTree(repoResources)

	// No resource is written, so nothing is recorded.
	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, mock.Anything).Return()

	options := provisioningV0.ExportJobOptions{Resources: []provisioningV0.ResourceRef{folderRef("top"), folderRef("middle")}}

	err := ExportSpecificResources(t.Context(), options, folderClient, resourceClients, repoResources, progress, false)
	require.NoError(t, err)

	require.Equal(t, 3, tree().Count())
	_, found := tree().Get("outer")
	require.False(t, found, "the parent of the top named folder must not be exported")
	leaf, ok := tree().DirPath("leaf", "")
	require.True(t, ok)
	require.Equal(t, "top/middle/leaf", leaf.Path)
}

// TestExportSpecificResources_NamedResourceInsideFolderDoesNotAddAncestors
// verifies that a resource named together with a folder that contains it does not
// bring the ancestors of that folder back into the export.
func TestExportSpecificResources_NamedResourceInsideFolderDoesNotAddAncestors(t *testing.T) {
	dashClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"in-c": dashboardInFolder("in-c", "c"),
	}}}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("SupportedResources").Return(resources.SupportedProvisioningResources)
	resourceClients.On("ForKind", mock.Anything, folderGVK()).Return(emptyFolderClient(), resources.FolderResource, nil)
	resourceClients.On("ForKind", mock.Anything, dashboardGVK()).Return(dashClient, resources.DashboardResource, nil)

	folderClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"a": folderObject("a", ""),
		"b": folderObject("b", "a"),
		"c": folderObject("c", "b"),
	}}}

	repoResources := resources.NewMockRepositoryResources(t)
	tree := captureFolderTree(repoResources)
	expectWrite(repoResources, "in-c")

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, mock.Anything).Return()
	progress.On("Record", mock.Anything, mock.Anything).Return()
	progress.On("TooManyErrors").Return(nil)

	options := provisioningV0.ExportJobOptions{Resources: []provisioningV0.ResourceRef{dashboardRef("in-c"), folderRef("b")}}

	err := ExportSpecificResources(t.Context(), options, folderClient, resourceClients, repoResources, progress, false)
	require.NoError(t, err)

	require.Equal(t, 2, tree().Count())
	_, found := tree().Get("a")
	require.False(t, found, "the parent of the named folder must not be exported")
	repoResources.AssertNumberOfCalls(t, "WriteResourceFileFromObject", 1)
}

// TestExportSpecificResources_FolderLibraryPanelsAreConverted verifies that a
// library panel found through a folder ref goes through the same client and
// conversion as a bulk export, so the settings kept only in the status survive.
func TestExportSpecificResources_FolderLibraryPanelsAreConverted(t *testing.T) {
	alpha, beta := dashv0.LibraryPanelResourceInfo, dashv1beta1.LibraryPanelResourceInfo
	panel := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": alpha.GroupVersion().String(),
		"kind":       "LibraryPanel",
		"metadata": map[string]any{
			"name":        "panel",
			"annotations": map[string]any{"grafana.app/folder": "team"},
		},
		"spec":   map[string]any{"title": "Panel", "type": "text", "additionalProperties": map[string]any{}},
		"status": map[string]any{"missing": map[string]any{"maxDataPoints": int64(200)}},
	}}
	panelClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{"panel": panel}}}

	resourceClients := resources.NewMockResourceClients(t)
	resourceClients.On("SupportedResources").Return([]resources.SupportedResource{
		{GroupKind: resources.FolderKind.GroupKind(), Capabilities: sets.New(resources.CapabilityFolder)},
		{GroupKind: alpha.GroupVersionKind().GroupKind(), Capabilities: sets.New(resources.CapabilityFolder)},
	})
	resourceClients.On("ForKind", mock.Anything, folderGVK()).Return(emptyFolderClient(), resources.FolderResource, nil)
	resourceClients.On("ForKind", mock.Anything, schema.GroupVersionKind{Group: alpha.GroupVersionKind().Group, Kind: alpha.GroupVersionKind().Kind}).
		Return(panelClient, alpha.GroupVersionResource(), nil)
	resourceClients.On("ForKind", mock.Anything, beta.GroupVersionKind()).
		Return(nil, schema.GroupVersionResource{}, &meta.NoKindMatchError{GroupKind: beta.GroupVersionKind().GroupKind()})

	folderClient := &mockListAndGet{mockGetByName{items: map[string]*unstructured.Unstructured{
		"team": folderObject("team", ""),
	}}}

	repoResources := resources.NewMockRepositoryResources(t)
	expectFolderExport(repoResources, 1)
	var written *unstructured.Unstructured
	repoResources.On("WriteResourceFileFromObject", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) { written = args.Get(1).(*unstructured.Unstructured) }).
		Return("panel.json", 0, nil).Once()

	progress := jobs.NewMockJobProgressRecorder(t)
	progress.On("SetMessage", mock.Anything, mock.Anything).Return()
	progress.On("Record", mock.Anything, mock.Anything).Return()
	progress.On("TooManyErrors").Return(nil)

	options := provisioningV0.ExportJobOptions{Resources: []provisioningV0.ResourceRef{folderRef("team")}}

	err := ExportSpecificResources(t.Context(), options, folderClient, resourceClients, repoResources, progress, false)
	require.NoError(t, err)

	require.NotNil(t, written)
	settings, found, err := unstructured.NestedMap(written.Object, "spec", "additionalProperties")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, map[string]any{"maxDataPoints": int64(200)}, settings)
}
