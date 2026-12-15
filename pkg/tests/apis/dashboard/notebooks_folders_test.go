package dashboards

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"

	dashboardV2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	foldersV1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// Notebooks live in folders (or at the root) and are authorized by folder grants: a grant on
// one folder must not leak to another, and notebooks created before folder support (no folder
// annotation) keep following the root/General grants.
func TestIntegrationNotebooksFolderAuthorization(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	ctx := t.Context()

	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		AppModeProduction:    true,
		DisableAnonymous:     true,
		APIServerStorageType: "unified",
		EnableFeatureToggles: []string{featuremgmt.FlagDashboardNotebooks},
	})
	defer helper.Shutdown()

	nbGVR := schema.GroupVersionResource{
		Group:    dashboardV2beta1.GROUP,
		Version:  dashboardV2beta1.VERSION,
		Resource: "notebooks",
	}
	client := func(user apis.User) *apis.K8sResourceClient {
		return helper.GetResourceClient(apis.ResourceClientArgs{User: user, GVR: nbGVR})
	}
	folderClient := helper.GetResourceClient(apis.ResourceClientArgs{
		User: helper.Org1.Admin,
		GVR:  foldersV1.FolderResourceInfo.GroupVersionResource(),
	})
	createFolder := func(name string) string {
		obj := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": foldersV1.FolderResourceInfo.GroupVersion().String(),
			"kind":       foldersV1.FolderResourceInfo.GroupVersionKind().Kind,
			"metadata":   map[string]any{"name": name},
			"spec":       map[string]any{"title": name},
		}}
		out, err := folderClient.Resource.Create(ctx, obj, metav1.CreateOptions{})
		require.NoError(t, err)
		return out.GetName()
	}
	createInFolder := func(c *apis.K8sResourceClient, name, folderUID string) (*unstructured.Unstructured, error) {
		obj := notebookObject(name, "In folder")
		if folderUID != "" {
			obj.SetAnnotations(map[string]string{utils.AnnoKeyFolder: folderUID})
		}
		return c.Resource.Create(ctx, obj, metav1.CreateOptions{})
	}

	folderA := createFolder("nbfolder-a")
	folderB := createFolder("nbfolder-b")

	admin := client(helper.Org1.Admin)
	_, err := createInFolder(admin, "nb-root", "")
	require.NoError(t, err, "a notebook without a folder (legacy shape) must still be creatable")
	_, err = createInFolder(admin, "nb-in-a", folderA)
	require.NoError(t, err)
	_, err = createInFolder(admin, "nb-in-b", folderB)
	require.NoError(t, err)

	t.Run("viewer reads root and folder notebooks", func(t *testing.T) {
		c := client(helper.Org1.Viewer)
		for _, name := range []string{"nb-root", "nb-in-a", "nb-in-b"} {
			_, err := c.Resource.Get(ctx, name, metav1.GetOptions{})
			require.NoError(t, err, name)
		}
	})

	t.Run("editor can create in a folder and move a notebook between folders", func(t *testing.T) {
		c := client(helper.Org1.Editor)
		created, err := createInFolder(c, "nb-editor", folderA)
		require.NoError(t, err)

		move := []byte(`[{"op":"replace","path":"/metadata/annotations/grafana.app~1folder","value":"` + folderB + `"}]`)
		moved, err := c.Resource.Patch(ctx, created.GetName(), types.JSONPatchType, move, metav1.PatchOptions{})
		require.NoError(t, err)
		require.Equal(t, folderB, moved.GetAnnotations()[utils.AnnoKeyFolder])

		// Moving back to the root (legacy shape) must also work.
		toRoot := []byte(`[{"op":"remove","path":"/metadata/annotations/grafana.app~1folder"}]`)
		_, err = c.Resource.Patch(ctx, created.GetName(), types.JSONPatchType, toRoot, metav1.PatchOptions{})
		require.NoError(t, err)
	})

	t.Run("a restricted folder is closed to viewers and editors", func(t *testing.T) {
		restricted := createFolder("nbfolder-restricted")
		_, err := createInFolder(admin, "nb-restricted", restricted)
		require.NoError(t, err)

		// Folders start out open to the Viewer and Editor roles; empty the list to restrict this one.
		set := apis.DoRequest(helper, apis.RequestParams{
			User:   helper.Org1.Admin,
			Method: http.MethodPost,
			Path:   "/api/folders/" + restricted + "/permissions",
			Body:   []byte(`{"items":[]}`),
		}, &map[string]any{})
		require.Equal(t, http.StatusOK, set.Response.StatusCode, string(set.Body))

		for name, user := range map[string]apis.User{"viewer": helper.Org1.Viewer, "editor": helper.Org1.Editor} {
			c := client(user)
			_, err := c.Resource.Get(ctx, "nb-restricted", metav1.GetOptions{})
			require.True(t, apierrors.IsForbidden(err), "%s read: expected Forbidden, got %v", name, err)

			_, err = createInFolder(c, "nb-"+name+"-restricted", restricted)
			require.True(t, apierrors.IsForbidden(err), "%s create: expected Forbidden, got %v", name, err)

			err = c.Resource.Delete(ctx, "nb-restricted", metav1.DeleteOptions{})
			require.True(t, apierrors.IsForbidden(err), "%s delete: expected Forbidden, got %v", name, err)
		}

		_, err = client(helper.Org1.Admin).Resource.Get(ctx, "nb-restricted", metav1.GetOptions{})
		require.NoError(t, err, "admin keeps access")
	})

	t.Run("a grant on one folder does not leak to another", func(t *testing.T) {
		limited := helper.CreateUser("nb-folder-a-only", apis.Org1, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{{
			Actions:           []string{"notebooks:read", "notebooks:write", "notebooks:create", "folders:read"},
			Resource:          "folders",
			ResourceAttribute: "uid",
			ResourceID:        folderA,
		}})
		c := client(limited)

		_, err := c.Resource.Get(ctx, "nb-in-a", metav1.GetOptions{})
		require.NoError(t, err, "folder A notebook must be readable")

		_, err = c.Resource.Get(ctx, "nb-in-b", metav1.GetOptions{})
		require.True(t, apierrors.IsForbidden(err), "folder B notebook: expected Forbidden, got %v", err)

		_, err = c.Resource.Get(ctx, "nb-root", metav1.GetOptions{})
		require.True(t, apierrors.IsForbidden(err), "root notebook: expected Forbidden, got %v", err)

		list, err := c.Resource.List(ctx, metav1.ListOptions{})
		require.NoError(t, err)
		require.Len(t, list.Items, 1, "list must be filtered to the permitted folder")
		require.Equal(t, "nb-in-a", list.Items[0].GetName())

		_, err = createInFolder(c, "nb-limited-a", folderA)
		require.NoError(t, err, "create in the granted folder")
		_, err = createInFolder(c, "nb-limited-b", folderB)
		require.True(t, apierrors.IsForbidden(err), "create in another folder: expected Forbidden, got %v", err)
	})
}

func notebookObject(name, title string) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{
			"title":    title,
			"elements": map[string]any{},
			"layout": map[string]any{
				"kind": "NotebookLayout",
				"spec": map[string]any{"cells": []any{}},
			},
		},
	}}
	obj.SetName(name)
	obj.SetAPIVersion(dashboardV2beta1.APIVERSION)
	obj.SetKind("Notebook")
	return obj
}
