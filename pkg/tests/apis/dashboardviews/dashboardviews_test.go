package dashboardviews

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/tests/apis"
	"github.com/grafana/grafana/pkg/tests/testinfra"
	"github.com/grafana/grafana/pkg/util/testutil"
)

var savedViewsGVR = schema.GroupVersionResource{
	Group:    "dashboardviews.grafana.app",
	Version:  "v0alpha1",
	Resource: "saveddashboardviews",
}

const maxViewsPerDashboard = 100

func viewsClient(helper *apis.K8sTestHelper, user apis.User, namespace string) *apis.K8sResourceClient {
	return helper.GetResourceClient(apis.ResourceClientArgs{User: user, Namespace: namespace, GVR: savedViewsGVR})
}

func buildView(dashboardUID, name string, variables []any) *unstructured.Unstructured {
	if variables == nil {
		variables = []any{}
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": savedViewsGVR.GroupVersion().String(),
		"kind":       "SavedDashboardView",
		"metadata":   map[string]any{"generateName": "view-"},
		"spec": map[string]any{
			"dashboardUID": dashboardUID,
			"name":         name,
			"timeRange":    map[string]any{"from": "now-6h", "to": "now"},
			"variables":    variables,
		},
	}}
}

// bigVariables returns about 58KB of spec, under the per-spec cap but large enough that a page of
// a few dozen views reaches the storage page size.
func bigVariables() []any {
	values := make([]any, 58)
	for i := range values {
		values[i] = strings.Repeat("x", 1000)
	}
	return []any{map[string]any{"name": "big", "type": "custom", "value": values}}
}

func createDashboard(t *testing.T, helper *apis.K8sTestHelper, folderUID, title string) string {
	t.Helper()
	rsp := apis.DoRequest(helper, apis.RequestParams{
		User:   helper.Org1.Admin,
		Method: http.MethodPost,
		Path:   "/api/dashboards/db",
		Body:   []byte(fmt.Sprintf(`{"dashboard":{"title":%q},"folderUid":%q,"overwrite":false}`, title, folderUID)),
	}, &map[string]any{})
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
	uid, ok := (*rsp.Result)["uid"].(string)
	require.True(t, ok)
	return uid
}

func createFolder(t *testing.T, helper *apis.K8sTestHelper, title string) string {
	t.Helper()
	rsp := apis.DoRequest(helper, apis.RequestParams{
		User:   helper.Org1.Admin,
		Method: http.MethodPost,
		Path:   "/api/folders",
		Body:   []byte(fmt.Sprintf(`{"title":%q}`, title)),
	}, &map[string]any{})
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
	uid, ok := (*rsp.Result)["uid"].(string)
	require.True(t, ok)
	return uid
}

func listNames(t *testing.T, ctx context.Context, c *apis.K8sResourceClient, opts metav1.ListOptions) []string {
	t.Helper()
	var names []string
	for {
		list, err := c.Resource.List(ctx, opts)
		require.NoError(t, err)
		for _, item := range list.Items {
			names = append(names, item.GetName())
		}
		// Large views end a page early, so follow continue tokens to see every item.
		if list.GetContinue() == "" {
			return names
		}
		opts.Continue = list.GetContinue()
	}
}

func TestIntegrationSavedDashboardViews(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		DisableAnonymous:        true,
		DisableAuthZClientCache: true,
		EnableFeatureToggles:    []string{featuremgmt.FlagGrafanaSavedDashboardViews},
	})
	t.Cleanup(helper.Shutdown)
	ctx := t.Context()

	folderUID := createFolder(t, helper, "views-folder")
	dashInFolder := createDashboard(t, helper, folderUID, "in folder")
	otherDash := createDashboard(t, helper, "", "other")

	// Folder-inherited: no grant on the dashboard itself.
	folderReader := helper.CreateUser("views-folder-reader", apis.Org1, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{{
		Actions:           []string{dashboards.ActionDashboardsRead, folder.ActionFoldersRead},
		Resource:          "folders",
		ResourceID:        folderUID,
		ResourceAttribute: "uid",
	}})
	noPermission := helper.CreateUser("views-no-permission", apis.Org1, org.RoleNone, nil)
	otherViewer := helper.CreateUser("views-other-viewer", apis.Org1, org.RoleViewer, nil)

	ns := helper.Namespacer(helper.Org1.OrgID)
	admin := viewsClient(helper, helper.Org1.Admin, ns)
	viewer := viewsClient(helper, helper.Org1.Viewer, ns)
	other := viewsClient(helper, otherViewer, ns)
	inherited := viewsClient(helper, folderReader, ns)
	denied := viewsClient(helper, noPermission, ns)

	t.Run("a viewer creates, reads, lists, updates and deletes their own view", func(t *testing.T) {
		created, err := viewer.Resource.Create(ctx, buildView(dashInFolder, "mine", nil), metav1.CreateOptions{})
		require.NoError(t, err)
		name := created.GetName()
		require.NotEmpty(t, created.GetAnnotations()[utils.AnnoKeyCreatedBy])

		_, err = viewer.Resource.Get(ctx, name, metav1.GetOptions{})
		require.NoError(t, err)
		sel := metav1.ListOptions{FieldSelector: "spec.dashboardUID=" + dashInFolder}
		require.Contains(t, listNames(t, ctx, viewer, sel), name)

		_, err = viewer.Resource.Patch(ctx, name, types.MergePatchType, []byte(`{"spec":{"name":"renamed"}}`), metav1.PatchOptions{})
		require.NoError(t, err)
		require.NoError(t, viewer.Resource.Delete(ctx, name, metav1.DeleteOptions{}))
	})

	t.Run("a folder-inherited viewer reads but only manages their own views", func(t *testing.T) {
		shared, err := admin.Resource.Create(ctx, buildView(dashInFolder, "shared", nil), metav1.CreateOptions{})
		require.NoError(t, err)

		_, err = inherited.Resource.Get(ctx, shared.GetName(), metav1.GetOptions{})
		require.NoError(t, err)
		require.Contains(t, listNames(t, ctx, inherited, metav1.ListOptions{}), shared.GetName())

		_, err = inherited.Resource.Patch(ctx, shared.GetName(), types.MergePatchType, []byte(`{"spec":{"name":"hijacked"}}`), metav1.PatchOptions{})
		require.True(t, apierrors.IsForbidden(err), "expected 403, got %v", err)
		require.True(t, apierrors.IsForbidden(inherited.Resource.Delete(ctx, shared.GetName(), metav1.DeleteOptions{})))

		mine, err := inherited.Resource.Create(ctx, buildView(dashInFolder, "mine", nil), metav1.CreateOptions{})
		require.NoError(t, err)
		require.NoError(t, inherited.Resource.Delete(ctx, mine.GetName(), metav1.DeleteOptions{}))
	})

	t.Run("a viewer can't change another viewer's view, but a dashboard admin can", func(t *testing.T) {
		theirs, err := viewer.Resource.Create(ctx, buildView(dashInFolder, "theirs", nil), metav1.CreateOptions{})
		require.NoError(t, err)

		_, err = other.Resource.Get(ctx, theirs.GetName(), metav1.GetOptions{})
		require.NoError(t, err, "views are shared for reading")
		_, err = other.Resource.Patch(ctx, theirs.GetName(), types.MergePatchType, []byte(`{"spec":{"name":"x"}}`), metav1.PatchOptions{})
		require.True(t, apierrors.IsForbidden(err), "expected 403, got %v", err)
		require.True(t, apierrors.IsForbidden(other.Resource.Delete(ctx, theirs.GetName(), metav1.DeleteOptions{})))

		require.NoError(t, admin.Resource.Delete(ctx, theirs.GetName(), metav1.DeleteOptions{}))
	})

	t.Run("a user with no permission sees and does nothing", func(t *testing.T) {
		shared, err := admin.Resource.Create(ctx, buildView(dashInFolder, "hidden", nil), metav1.CreateOptions{})
		require.NoError(t, err)

		_, err = denied.Resource.Get(ctx, shared.GetName(), metav1.GetOptions{})
		require.True(t, apierrors.IsForbidden(err), "expected 403, got %v", err)
		require.NotContains(t, listNames(t, ctx, denied, metav1.ListOptions{}), shared.GetName())
		_, err = denied.Resource.Create(ctx, buildView(dashInFolder, "x", nil), metav1.CreateOptions{})
		require.True(t, apierrors.IsForbidden(err), "expected 403, got %v", err)
		require.True(t, apierrors.IsForbidden(denied.Resource.Delete(ctx, shared.GetName(), metav1.DeleteOptions{})))
	})

	t.Run("a view can't move to another dashboard", func(t *testing.T) {
		v, err := admin.Resource.Create(ctx, buildView(dashInFolder, "moving", nil), metav1.CreateOptions{})
		require.NoError(t, err)
		_, err = admin.Resource.Patch(ctx, v.GetName(), types.MergePatchType, []byte(fmt.Sprintf(`{"spec":{"dashboardUID":%q}}`, otherDash)), metav1.PatchOptions{})
		require.True(t, apierrors.IsBadRequest(err), "expected 400, got %v", err)
	})

	t.Run("creating a view for a missing or malformed dashboard is a 403", func(t *testing.T) {
		for _, uid := range []string{"does-not-exist", "a b", "x*y", "ä", ".."} {
			_, err := admin.Resource.Create(ctx, buildView(uid, "x", nil), metav1.CreateOptions{})
			require.True(t, apierrors.IsForbidden(err), "%q: expected 403, got %v", uid, err)
		}
	})

	t.Run("invalid specs are rejected", func(t *testing.T) {
		nullVars := buildView(dashInFolder, "null", nil)
		require.NoError(t, unstructured.SetNestedField(nullVars.Object, nil, "spec", "variables"))
		_, err := viewer.Resource.Create(ctx, nullVars, metav1.CreateOptions{})
		require.True(t, apierrors.IsInvalid(err), "null variables: expected 422, got %v", err)

		multi := buildView(dashInFolder, "multi", []any{map[string]any{
			"name": "f", "type": "adhoc",
			"filters": []any{map[string]any{"key": "k", "operator": "=|", "value": "v"}},
		}})
		_, err = viewer.Resource.Create(ctx, multi, metav1.CreateOptions{})
		require.True(t, apierrors.IsInvalid(err), "multi-value without values: expected 422, got %v", err)
	})

	t.Run("edits to a dashboard's default filters are stored and bounded", func(t *testing.T) {
		origin := []any{
			map[string]any{"key": "env", "operator": "=", "value": "dev"},
			map[string]any{"key": "cluster", "operator": "groupBy", "value": "", "dismissed": true},
		}
		withOrigin := func(originFilters []any) *unstructured.Unstructured {
			return buildView(dashInFolder, "origin", []any{map[string]any{
				"name": "f", "type": "adhoc", "filters": []any{}, "originFilters": originFilters,
			}})
		}

		created, err := viewer.Resource.Create(ctx, withOrigin(origin), metav1.CreateOptions{})
		require.NoError(t, err)
		got, err := viewer.Resource.Get(ctx, created.GetName(), metav1.GetOptions{})
		require.NoError(t, err)
		variables, _, err := unstructured.NestedSlice(got.Object, "spec", "variables")
		require.NoError(t, err)
		require.Equal(t, origin, variables[0].(map[string]any)["originFilters"])

		_, err = viewer.Resource.Create(ctx, withOrigin([]any{
			map[string]any{"key": "env", "operator": "=|", "value": "dev"},
		}), metav1.CreateOptions{})
		require.True(t, apierrors.IsInvalid(err), "multi-value origin filter without values: expected 422, got %v", err)
	})

	t.Run("metadata is bounded too", func(t *testing.T) {
		labels := map[string]any{}
		for i := 0; i < 8000; i++ {
			labels[fmt.Sprintf("label-%06d", i)] = "v"
		}
		v := buildView(dashInFolder, "labels", nil)
		v.SetLabels(nil)
		require.NoError(t, unstructured.SetNestedField(v.Object, labels, "metadata", "labels"))
		_, err := viewer.Resource.Create(ctx, v, metav1.CreateOptions{})
		require.Error(t, err)
		require.False(t, apierrors.IsInternalError(err), "got %v", err)
	})

	t.Run("deleted views stay hidden from other viewers", func(t *testing.T) {
		v, err := viewer.Resource.Create(ctx, buildView(dashInFolder, "gone", nil), metav1.CreateOptions{})
		require.NoError(t, err)
		require.NoError(t, viewer.Resource.Delete(ctx, v.GetName(), metav1.DeleteOptions{}))

		trash := metav1.ListOptions{LabelSelector: utils.LabelKeyGetTrash + "=true"}
		require.NotContains(t, listNames(t, ctx, other, trash), v.GetName())
		require.NotContains(t, listNames(t, ctx, other, metav1.ListOptions{}), v.GetName())
	})

	t.Run("a dashboard editor who deletes someone else's view is the one who sees it in the trash", func(t *testing.T) {
		editor := viewsClient(helper, helper.Org1.Editor, ns)
		v, err := viewer.Resource.Create(ctx, buildView(dashInFolder, "deleted-by-editor", nil), metav1.CreateOptions{})
		require.NoError(t, err)
		require.NoError(t, editor.Resource.Delete(ctx, v.GetName(), metav1.DeleteOptions{}))

		trash := metav1.ListOptions{LabelSelector: utils.LabelKeyGetTrash + "=true"}
		require.Contains(t, listNames(t, ctx, editor, trash), v.GetName())
		require.NotContains(t, listNames(t, ctx, viewer, trash), v.GetName())
	})

	t.Run("another org's admin can't reach this org's views", func(t *testing.T) {
		v, err := admin.Resource.Create(ctx, buildView(dashInFolder, "org1", nil), metav1.CreateOptions{})
		require.NoError(t, err)
		foreign := viewsClient(helper, helper.OrgB.Admin, ns)

		_, err = foreign.Resource.Get(ctx, v.GetName(), metav1.GetOptions{})
		require.True(t, apierrors.IsForbidden(err), "expected 403, got %v", err)
		_, err = foreign.Resource.List(ctx, metav1.ListOptions{})
		require.True(t, apierrors.IsForbidden(err), "expected 403, got %v", err)
		_, err = foreign.Resource.Create(ctx, buildView(dashInFolder, "x", nil), metav1.CreateOptions{})
		require.True(t, apierrors.IsForbidden(err), "expected 403, got %v", err)
	})

	// Large views end a storage list page early, so the cap only holds if the counter follows
	// continue tokens.
	t.Run("a dashboard holds at most 100 views, even large ones", func(t *testing.T) {
		capped := createDashboard(t, helper, "", "capped")
		for i := 0; i < maxViewsPerDashboard; i++ {
			_, err := admin.Resource.Create(ctx, buildView(capped, fmt.Sprintf("v%d", i), bigVariables()), metav1.CreateOptions{})
			require.NoError(t, err, "view %d", i+1)
		}
		_, err := admin.Resource.Create(ctx, buildView(capped, "one too many", nil), metav1.CreateOptions{})
		require.True(t, apierrors.IsInvalid(err), "expected 422, got %v", err)

		// Another dashboard is unaffected.
		_, err = admin.Resource.Create(ctx, buildView(otherDash, "fine", nil), metav1.CreateOptions{})
		require.NoError(t, err)
	})

	t.Run("views of a deleted dashboard are hidden", func(t *testing.T) {
		gone := createDashboard(t, helper, "", "to delete")
		v, err := admin.Resource.Create(ctx, buildView(gone, "orphan", nil), metav1.CreateOptions{})
		require.NoError(t, err)

		rsp := apis.DoRequest(helper, apis.RequestParams{User: helper.Org1.Admin, Method: http.MethodDelete, Path: "/api/dashboards/uid/" + gone}, &map[string]any{})
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))

		_, err = admin.Resource.Get(ctx, v.GetName(), metav1.GetOptions{})
		require.True(t, apierrors.IsForbidden(err) || apierrors.IsNotFound(err), "got %v", err)
		require.NotContains(t, listNames(t, ctx, admin, metav1.ListOptions{}), v.GetName())
	})
}

func TestIntegrationSavedDashboardViewsAnonymous(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{
		AnonymousUserRole:       org.RoleViewer,
		DisableAuthZClientCache: true,
		EnableFeatureToggles:    []string{featuremgmt.FlagGrafanaSavedDashboardViews},
	})
	t.Cleanup(helper.Shutdown)

	dash := createDashboard(t, helper, "", "anonymous")
	admin := viewsClient(helper, helper.Org1.Admin, helper.Namespacer(helper.Org1.OrgID))
	view, err := admin.Resource.Create(t.Context(), buildView(dash, "shared", nil), metav1.CreateOptions{})
	require.NoError(t, err)

	path := "/apis/" + savedViewsGVR.Group + "/" + savedViewsGVR.Version + "/namespaces/default/" + savedViewsGVR.Resource
	// No User sends the request without credentials, so it is served as the anonymous identity.
	request := func(method, p string, body []byte) int {
		contentType := ""
		if method == http.MethodPatch {
			contentType = string(types.MergePatchType)
		}
		rsp := apis.DoRequest(helper, apis.RequestParams{Method: method, Path: p, Body: body, ContentType: contentType}, &map[string]any{})
		return rsp.Response.StatusCode
	}

	require.Equal(t, http.StatusOK, request(http.MethodGet, path+"/"+view.GetName(), nil), "anonymous viewers can read shared views")
	require.Equal(t, http.StatusOK, request(http.MethodGet, path+"?fieldSelector=spec.dashboardUID%3D"+dash, nil))

	create, err := buildView(dash, "anon", nil).MarshalJSON()
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, request(http.MethodPost, path, create), "anonymous create")
	require.Equal(t, http.StatusForbidden, request(http.MethodPatch, path+"/"+view.GetName(), []byte(`{"spec":{"name":"x"}}`)), "anonymous update")
	require.Equal(t, http.StatusForbidden, request(http.MethodDelete, path+"/"+view.GetName(), nil), "anonymous delete")
}

func TestIntegrationSavedDashboardViewsFlagOff(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := apis.NewK8sTestHelper(t, testinfra.GrafanaOpts{DisableAnonymous: true, DisableAuthZClientCache: true})
	t.Cleanup(helper.Shutdown)

	admin := viewsClient(helper, helper.Org1.Admin, helper.Namespacer(helper.Org1.OrgID))
	_, err := admin.Resource.List(t.Context(), metav1.ListOptions{})
	require.True(t, apierrors.IsForbidden(err), "expected 403, got %v", err)
	_, err = admin.Resource.Create(t.Context(), buildView("any", "x", nil), metav1.CreateOptions{})
	require.True(t, apierrors.IsForbidden(err), "expected 403, got %v", err)
}
