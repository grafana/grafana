package annotations

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"

	annotationV0 "github.com/grafana/grafana/apps/annotation/pkg/apis/annotation/v0alpha1"
	annotationv1beta1 "github.com/grafana/grafana/apps/annotation/pkg/apis/annotation/v1beta1"
	dashv1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	annotationReg "github.com/grafana/grafana/pkg/registry/apps/annotation"
	annotationmodels "github.com/grafana/grafana/pkg/services/annotations"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

var gvr = schema.GroupVersionResource{
	Group:    "annotation.grafana.app",
	Version:  "v0alpha1",
	Resource: "annotations",
}

func TestMain(m *testing.M) {
	apiserver.Run(m)
}

type annotationEnvironment struct {
	*apiserver.Environment
	Org1 apiserver.OrgUsers
}

func setupTest(t *testing.T) (*annotationEnvironment, dynamic.ResourceInterface) {
	t.Helper()
	return setupTestWithOpts(t, "memory", apiserver.Options{})
}

func setupTestZanzana(t *testing.T) (*annotationEnvironment, dynamic.ResourceInterface) {
	t.Helper()
	opts := apiserver.WithZanzana(apiserver.Options{
		Configure: func(cfg *setting.Cfg) {
			db := cfg.Raw.Section("database")
			db.Key("max_open_conn").SetValue("10")
			db.Key("max_idle_conn").SetValue("10")
		},
		Register: func(env *apiserver.Environment) { env.RegisterIAM(t) },
	}, setting.ZanzanaReconcilerModeMT, 100*time.Millisecond, true)
	helper, client := setupTestWithOpts(t, "memory", opts)
	helper.AwaitZanzanaReconcile(t, helper.Org1.Admin)
	return helper, client
}

func setupTestWithOpts(t *testing.T, storageBackend string, opts apiserver.Options) (*annotationEnvironment, dynamic.ResourceInterface) {
	t.Helper()
	testutil.SkipIntegrationTestInShortMode(t)

	opts.FeatureFlags = append(opts.FeatureFlags, featuremgmt.FlagAppPlatformGrpcClientAuth)
	configure := opts.Configure
	opts.Configure = func(cfg *setting.Cfg) {
		cfg.AnnotationAppPlatform.Enabled = true
		cfg.AnnotationAppPlatform.StoreBackend = storageBackend
		if configure != nil {
			configure(cfg)
		}
	}
	register := opts.Register
	opts.Register = func(env *apiserver.Environment) {
		env.RegisterDashboards()
		installer, err := annotationReg.RegisterAppInstaller(env.Cfg, env.AnnotationRepository, env.AnnotationCleaner,
			env.AccessClient, env.RestConfigProvider, env.Registry, env.Tracer)
		require.NoError(t, err)
		env.Registrar.RegisterAppInstaller(installer)
		if register != nil {
			register(env)
		}
	}
	env := apiserver.New(t, opts)
	helper := &annotationEnvironment{
		Environment: env,
		Org1:        env.CreateOrgUsers(t, apiserver.OrgUsersArgs{GrafanaAdmin: true}),
	}
	client := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User: helper.Org1.Admin,
		GVR:  gvr,
	})

	return helper, client
}

func newAnnotation(text string, tags ...string) *unstructured.Unstructured {
	tagSlice := make([]any, len(tags))
	for i, t := range tags {
		tagSlice[i] = t
	}
	return &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "annotation.grafana.app/v0alpha1",
			"kind":       "Annotation",
			"metadata": map[string]any{
				"generateName": "a-",
			},
			"spec": map[string]any{
				"text": text,
				"time": time.Now().UnixMilli(),
				"tags": tagSlice,
			},
		},
	}
}

func TestIntegrationAnnotationCreate(t *testing.T) {
	t.Parallel()
	_, client := setupTest(t)
	ctx := t.Context()

	created, err := client.Create(ctx, newAnnotation("create test", "t1"), metav1.CreateOptions{})
	require.NoError(t, err)
	require.NotEmpty(t, created.GetName())

	text, _, _ := unstructured.NestedString(created.Object, "spec", "text")
	require.Equal(t, "create test", text)

	tags, _, _ := unstructured.NestedStringSlice(created.Object, "spec", "tags")
	require.Equal(t, []string{"t1"}, tags)
}

func TestIntegrationAnnotationGet(t *testing.T) {
	t.Parallel()
	_, client := setupTest(t)
	ctx := t.Context()

	created, err := client.Create(ctx, newAnnotation("get test"), metav1.CreateOptions{})
	require.NoError(t, err)

	fetched, err := client.Get(ctx, created.GetName(), metav1.GetOptions{})
	require.NoError(t, err)

	text, _, _ := unstructured.NestedString(fetched.Object, "spec", "text")
	require.Equal(t, "get test", text)
}

func TestIntegrationAnnotationList(t *testing.T) {
	t.Parallel()
	_, client := setupTest(t)
	ctx := t.Context()

	_, err := client.Create(ctx, newAnnotation("one annotation"), metav1.CreateOptions{})
	require.NoError(t, err)
	_, err = client.Create(ctx, newAnnotation("another annotation"), metav1.CreateOptions{})
	require.NoError(t, err)

	list, err := client.List(ctx, metav1.ListOptions{})
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(list.Items), 2)
}

func TestIntegrationAnnotationUpdate(t *testing.T) {
	t.Parallel()
	_, client := setupTest(t)
	ctx := t.Context()

	created, err := client.Create(ctx, newAnnotation("before update", "old"), metav1.CreateOptions{})
	require.NoError(t, err)

	created.Object["spec"].(map[string]any)["text"] = "after update"
	created.Object["spec"].(map[string]any)["tags"] = []any{"new"}

	updated, err := client.Update(ctx, created, metav1.UpdateOptions{})
	require.NoError(t, err)

	text, _, _ := unstructured.NestedString(updated.Object, "spec", "text")
	require.Equal(t, "after update", text)

	tags, _, _ := unstructured.NestedStringSlice(updated.Object, "spec", "tags")
	require.Equal(t, []string{"new"}, tags)

	fetched, err := client.Get(ctx, created.GetName(), metav1.GetOptions{})
	require.NoError(t, err)
	text, _, _ = unstructured.NestedString(fetched.Object, "spec", "text")
	require.Equal(t, "after update", text)
}

func TestIntegrationAnnotationPatch(t *testing.T) {
	t.Parallel()
	_, client := setupTest(t)
	ctx := t.Context()

	created, err := client.Create(ctx, newAnnotation("original text", "tag1", "tag2"), metav1.CreateOptions{})
	require.NoError(t, err)

	patched, err := client.Patch(ctx, created.GetName(), types.MergePatchType, []byte(`{
		"spec": {
			"text": "patched text",
			"tags": ["patched"]
		}
	}`), metav1.PatchOptions{})
	require.NoError(t, err)

	patchedText, _, _ := unstructured.NestedString(patched.Object, "spec", "text")
	require.Equal(t, "patched text", patchedText)

	patchedTags, _, _ := unstructured.NestedStringSlice(patched.Object, "spec", "tags")
	require.Equal(t, []string{"patched"}, patchedTags)

	fetched, err := client.Get(ctx, created.GetName(), metav1.GetOptions{})
	require.NoError(t, err)
	text, _, _ := unstructured.NestedString(fetched.Object, "spec", "text")
	require.Equal(t, "patched text", text)
}

func TestIntegrationAnnotationDelete(t *testing.T) {
	t.Parallel()
	_, client := setupTest(t)
	ctx := t.Context()

	created, err := client.Create(ctx, newAnnotation("delete me"), metav1.CreateOptions{})
	require.NoError(t, err)

	err = client.Delete(ctx, created.GetName(), metav1.DeleteOptions{})
	require.NoError(t, err)

	_, err = client.Get(ctx, created.GetName(), metav1.GetOptions{})
	require.Error(t, err)
}

func TestIntegrationAnnotationSearch(t *testing.T) {
	t.Parallel()
	helper, client := setupTest(t)
	ctx := t.Context()

	// Create two annotations with different tags
	_, err := client.Create(ctx, newAnnotation("first", "search-a"), metav1.CreateOptions{})
	require.NoError(t, err)
	_, err = client.Create(ctx, newAnnotation("second", "search-b"), metav1.CreateOptions{})
	require.NoError(t, err)

	namespace := helper.Org1.Admin.Identity.GetNamespace()
	basePath := fmt.Sprintf("/apis/annotation.grafana.app/v0alpha1/namespaces/%s/search", namespace)

	// Search without filters should return both
	rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User: helper.Org1.Admin,
		Path: basePath,
	}, &annotationV0.AnnotationList{})
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode)
	require.GreaterOrEqual(t, len(rsp.Result.Items), 2)

	// Search filtered by tag should narrow results
	rsp = apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User: helper.Org1.Admin,
		Path: basePath + "?tag=search-a",
	}, &annotationV0.AnnotationList{})
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode)
	require.GreaterOrEqual(t, len(rsp.Result.Items), 1)
	for _, item := range rsp.Result.Items {
		require.Contains(t, item.Spec.Tags, "search-a")
	}
}

func TestIntegrationAnnotationDashboardFilters(t *testing.T) {
	t.Parallel()
	helper, client := setupTestWithOpts(t, "legacy-sql", apiserver.Options{})
	ctx := t.Context()
	dashboards := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User: helper.Org1.Admin, GVR: dashv1.DashboardResourceInfo.GroupVersionResource(),
	})
	createDashboard := func(uid string) {
		t.Helper()
		_, err := dashboards.Create(ctx, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": dashv1.DashboardResourceInfo.GroupVersion().String(),
			"kind":       "Dashboard",
			"metadata":   map[string]any{"name": uid},
			"spec": map[string]any{"title": uid, "schemaVersion": int64(41), "panels": []any{
				map[string]any{"id": int64(7), "type": "text"},
				map[string]any{"id": int64(8), "type": "text"},
			}},
		}}, metav1.CreateOptions{})
		require.NoError(t, err)
	}
	const dashboard, other = "annotation-filters", "annotation-filters-other"
	createDashboard(dashboard)
	createDashboard(other)

	type result struct {
		name    string
		panel   int64
		timeEnd int64
	}
	createRegion := func(uid string, panel, from, to int64) result {
		t.Helper()
		region := newAnnotation(uid)
		region.Object["spec"] = map[string]any{"text": uid, "time": from, "timeEnd": to, "dashboardUID": uid, "panelID": panel}
		created, err := client.Create(ctx, region, metav1.CreateOptions{})
		require.NoError(t, err)
		return result{created.GetName(), panel, to}
	}
	const start int64 = 1740000000000
	first := createRegion(dashboard, 7, start+10, start+20)
	second := createRegion(dashboard, 8, start+30, start+40)
	otherRegion := createRegion(other, 7, start+10, start+20)
	namespace := helper.Org1.Admin.Identity.GetNamespace()
	searchPath := fmt.Sprintf("/apis/%s/namespaces/%s/search", gvr.GroupVersion(), namespace)

	for _, tc := range []struct {
		name, uid       string
		panel, from, to int64
		want            []result
	}{
		{name: "dashboard", uid: dashboard, want: []result{first, second}},
		{name: "other dashboard", uid: other, panel: 7, want: []result{otherRegion}},
		{name: "first panel", uid: dashboard, panel: 7, want: []result{first}},
		{name: "second panel", uid: dashboard, panel: 8, want: []result{second}},
		{name: "unused panel", uid: dashboard, panel: 9},
		{name: "first window", uid: dashboard, from: start + 11, to: start + 19, want: []result{first}},
		{name: "second window", uid: dashboard, from: start + 31, to: start + 39, want: []result{second}},
		{name: "window ends at region start", uid: dashboard, from: start + 5, to: start + 10, want: []result{first}},
		{name: "window starts at region end", uid: dashboard, from: start + 20, to: start + 25, want: []result{first}},
		{name: "gap between regions", uid: dashboard, from: start + 21, to: start + 29},
	} {
		query := url.Values{"dashboardUID": {tc.uid}}
		if tc.from != 0 {
			query.Set("from", strconv.FormatInt(tc.from, 10))
			query.Set("to", strconv.FormatInt(tc.to, 10))
		}
		if tc.panel != 0 {
			query.Set("panelId", strconv.FormatInt(tc.panel, 10))
		}
		legacy := getAnnotationResponse[[]annotationmodels.ItemDTO](t, helper, "/api/annotations?"+query.Encode())
		legacyResults := make([]result, 0, len(legacy))
		for _, region := range legacy {
			legacyResults = append(legacyResults, result{fmt.Sprintf("a-%d", region.ID), region.PanelID, region.TimeEnd})
		}
		require.ElementsMatch(t, tc.want, legacyResults, "%s (legacy)", tc.name)

		if tc.panel != 0 {
			query.Del("panelId")
			query.Set("panelID", strconv.FormatInt(tc.panel, 10))
		}
		search := getAnnotationResponse[annotationV0.AnnotationList](t, helper, searchPath+"?"+query.Encode())
		require.NotNil(t, search.Items)
		searchResults := make([]result, 0, len(search.Items))
		for _, region := range search.Items {
			require.NotNil(t, region.Spec.PanelID)
			require.NotNil(t, region.Spec.TimeEnd)
			searchResults = append(searchResults, result{region.Name, *region.Spec.PanelID, *region.Spec.TimeEnd})
		}
		require.ElementsMatch(t, tc.want, searchResults, "%s (Kubernetes)", tc.name)
	}
}

func getAnnotationResponse[T any](t *testing.T, helper *annotationEnvironment, path string) T {
	t.Helper()
	response := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{User: helper.Org1.Admin, Path: path}, (*json.RawMessage)(nil))
	require.Equal(t, http.StatusOK, response.Response.StatusCode, string(response.Body))
	var result T
	require.NoError(t, json.Unmarshal(response.Body, &result))
	return result
}

func TestIntegrationAnnotationTags(t *testing.T) {
	t.Parallel()
	helper, client := setupTest(t)
	ctx := t.Context()

	// Create annotations with distinct tag prefixes
	_, err := client.Create(ctx, newAnnotation("for tags", "env:prod"), metav1.CreateOptions{})
	require.NoError(t, err)
	_, err = client.Create(ctx, newAnnotation("for tags 2", "env:prod"), metav1.CreateOptions{})
	require.NoError(t, err)
	_, err = client.Create(ctx, newAnnotation("for tags 3", "region:us"), metav1.CreateOptions{})
	require.NoError(t, err)

	namespace := helper.Org1.Admin.Identity.GetNamespace()
	basePath := fmt.Sprintf("/apis/annotation.grafana.app/v0alpha1/namespaces/%s/tags", namespace)

	// Fetch all tags
	rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User: helper.Org1.Admin,
		Path: basePath,
	}, &annotationReg.TagResponse{})
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode)
	require.GreaterOrEqual(t, len(rsp.Result.Tags), 2)

	// Find our known tag and verify count
	var found bool
	for _, tag := range rsp.Result.Tags {
		if tag.Tag == "env:prod" {
			require.GreaterOrEqual(t, tag.Count, int64(2))
			found = true
		}
	}
	require.True(t, found, "expected to find tag env:prod")

	// Filter by prefix should only return matching tags
	rsp = apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User: helper.Org1.Admin,
		Path: basePath + "?prefix=env",
	}, &annotationReg.TagResponse{})
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode)
	require.GreaterOrEqual(t, len(rsp.Result.Tags), 1)
	for _, tag := range rsp.Result.Tags {
		require.Contains(t, tag.Tag, "env")
	}

	// A caller without organization annotation read is rejected with the handler's 403.
	errorRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User: helper.Org1.None,
		Path: basePath,
	}, &metav1.Status{})
	require.Equal(t, http.StatusForbidden, errorRsp.Response.StatusCode)

	status := errorRsp.Result
	require.NotNil(t, status)
	require.Equal(t, int32(http.StatusForbidden), status.Code)
	require.Equal(t, metav1.StatusReasonForbidden, status.Reason)
	require.Contains(t, status.Message, "requires the annotations:read permission with the organization scope")
}

// TestIntegrationOrganizationAnnotationZanzana covers org-scope annotation access when Zanzana is the authorizer.
func TestIntegrationOrganizationAnnotationZanzana(t *testing.T) {
	t.Parallel()
	helper, client := setupTestZanzana(t)
	ctx := t.Context()

	created, err := client.Create(ctx, newAnnotation("zanzana", "zanzana-tag"), metav1.CreateOptions{})
	require.NoError(t, err)

	_, err = client.Get(ctx, created.GetName(), metav1.GetOptions{})
	require.NoError(t, err)

	namespace := helper.Org1.Admin.Identity.GetNamespace()
	tagsPath := fmt.Sprintf("/apis/annotation.grafana.app/v0alpha1/namespaces/%s/tags", namespace)

	rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{User: helper.Org1.Admin, Path: tagsPath}, &annotationReg.TagResponse{})
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode)
	var found bool
	for _, tag := range rsp.Result.Tags {
		found = found || tag.Tag == "zanzana-tag"
	}
	require.True(t, found, "expected to find tag zanzana-tag")

	errorRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{User: helper.Org1.None, Path: tagsPath}, &metav1.Status{})
	require.Equal(t, http.StatusForbidden, errorRsp.Response.StatusCode)

	require.NoError(t, client.Delete(ctx, created.GetName(), metav1.DeleteOptions{}))
}

// TestIntegrationDashboardAnnotationZanzana covers dashboard-level grants when Zanzana is the authorizer.
func TestIntegrationDashboardAnnotationZanzana(t *testing.T) {
	t.Parallel()
	helper, _ := setupTestZanzana(t)
	ctx := t.Context()

	dashClient := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User: helper.Org1.Admin,
		GVR:  dashv1.DashboardResourceInfo.GroupVersionResource(),
	})
	dash, err := dashClient.Create(ctx, &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": dashv1.DashboardResourceInfo.GroupVersion().String(),
			"kind":       "Dashboard",
			"metadata":   map[string]any{"name": "anno-zanzana-dash"},
			"spec": map[string]any{
				"title":         "Annotation Zanzana",
				"schemaVersion": 39,
			},
		},
	}, metav1.CreateOptions{})
	require.NoError(t, err)

	newDashboardAnnotation := func() *unstructured.Unstructured {
		anno := newAnnotation("dashboard annotation")
		require.NoError(t, unstructured.SetNestedField(anno.Object, dash.GetName(), "spec", "dashboardUID"))
		return anno
	}
	clientFor := func(user apiserver.User) dynamic.ResourceInterface {
		return helper.GetResourceClient(t, apiserver.ResourceClientArgs{User: user, GVR: gvr})
	}

	// Only Admin has annotation access to every dashboard through its basic role, so everyone else needs a grant.
	_, err = clientFor(helper.Org1.None).Create(ctx, newDashboardAnnotation(), metav1.CreateOptions{})
	require.True(t, apierrors.IsForbidden(err), "expected forbidden before any grant, got %v", err)

	noneID, err := identity.UserIdentifier(helper.Org1.None.Identity.GetID())
	require.NoError(t, err)
	permsRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User:   helper.Org1.Admin,
		Method: http.MethodPost,
		Path:   "/api/dashboards/uid/" + dash.GetName() + "/permissions",
		Body: []byte(fmt.Sprintf(
			`{"items":[{"role":"Editor","permission":2},{"role":"Viewer","permission":1},{"userId":%d,"permission":2}]}`, noneID)),
	}, &map[string]any{})
	require.Equal(t, http.StatusOK, permsRsp.Response.StatusCode, string(permsRsp.Body))
	helper.AwaitZanzanaReconcile(t, helper.Org1.Admin)

	t.Run("admin, editor and a directly granted user can manage annotations on the dashboard", func(t *testing.T) {
		users := map[string]apiserver.User{"admin": helper.Org1.Admin, "editor": helper.Org1.Editor, "granted user": helper.Org1.None}
		for name, user := range users {
			client := clientFor(user)

			created, err := client.Create(ctx, newDashboardAnnotation(), metav1.CreateOptions{})
			require.NoError(t, err, name)

			_, err = client.Get(ctx, created.GetName(), metav1.GetOptions{})
			require.NoError(t, err, name)

			require.NoError(t, unstructured.SetNestedField(created.Object, "updated", "spec", "text"), name)
			_, err = client.Update(ctx, created, metav1.UpdateOptions{})
			require.NoError(t, err, name)

			require.NoError(t, client.Delete(ctx, created.GetName(), metav1.DeleteOptions{}), name)
		}
	})

	t.Run("viewer can read but not create or delete dashboard annotations", func(t *testing.T) {
		admin := clientFor(helper.Org1.Admin)
		created, err := admin.Create(ctx, newDashboardAnnotation(), metav1.CreateOptions{})
		require.NoError(t, err)

		viewer := clientFor(helper.Org1.Viewer)

		_, err = viewer.Get(ctx, created.GetName(), metav1.GetOptions{})
		require.NoError(t, err)

		_, err = viewer.Create(ctx, newDashboardAnnotation(), metav1.CreateOptions{})
		require.True(t, apierrors.IsForbidden(err), "expected forbidden on create, got %v", err)

		err = viewer.Delete(ctx, created.GetName(), metav1.DeleteOptions{})
		require.True(t, apierrors.IsForbidden(err), "expected forbidden on delete, got %v", err)

		require.NoError(t, admin.Delete(ctx, created.GetName(), metav1.DeleteOptions{}))
	})
}

func TestIntegrationAnnotationGraphite(t *testing.T) {
	t.Parallel()
	helper, client := setupTest(t)
	ctx := t.Context()

	namespace := helper.Org1.Admin.Identity.GetNamespace()
	path := fmt.Sprintf("/apis/annotation.grafana.app/v0alpha1/namespaces/%s/graphite", namespace)

	// Post a Graphite-format event with array tags and a data field; the response is the created Annotation resource.
	when := time.Now().Unix()
	rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User:   helper.Org1.Admin,
		Method: http.MethodPost,
		Path:   path,
		Body:   fmt.Appendf(nil, `{"what":"deployment","when":%d,"data":"v1.2.3","tags":["release","prod"]}`, when),
	}, &annotationV0.Annotation{})
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode)
	require.NotEmpty(t, rsp.Result.GetName())
	// `what` and `data` are joined into the text and the tags are preserved.
	require.Equal(t, "deployment\nv1.2.3", rsp.Result.Spec.Text)
	require.ElementsMatch(t, []string{"release", "prod"}, rsp.Result.Spec.Tags)

	// The created annotation is retrievable by the returned name.
	fetched, err := client.Get(ctx, rsp.Result.GetName(), metav1.GetOptions{})
	require.NoError(t, err)
	text, _, _ := unstructured.NestedString(fetched.Object, "spec", "text")
	require.Equal(t, "deployment\nv1.2.3", text)

	// An empty `what` is rejected.
	errorRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User:   helper.Org1.Admin,
		Method: http.MethodPost,
		Path:   path,
		Body:   []byte(`{"what":"","tags":[]}`),
	}, &metav1.Status{})
	require.Equal(t, http.StatusBadRequest, errorRsp.Response.StatusCode)

	status := errorRsp.Result
	require.NotNil(t, status)
	require.Equal(t, int32(http.StatusBadRequest), status.Code)
	require.Equal(t, metav1.StatusReasonBadRequest, status.Reason)
	require.Contains(t, status.Message, "what field should not be empty")
}

func TestIntegrationAnnotationVersions(t *testing.T) {
	t.Parallel()
	helper, v0Client := setupTest(t)
	ctx := t.Context()
	v1Client := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User: helper.Org1.Admin,
		GVR:  annotationv1beta1.GroupVersion.WithResource("annotations"),
	})
	v1beta1APIVersion := annotationv1beta1.GroupVersion.String()
	basePath := fmt.Sprintf("/apis/%s/namespaces/%s", v1beta1APIVersion, helper.Org1.Admin.Identity.GetNamespace())

	t.Run("discovery serves both versions and prefers v1beta1", func(t *testing.T) {
		rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
			User: helper.Org1.Admin,
			Path: "/apis/" + annotationv1beta1.APIGroup,
		}, &metav1.APIGroup{})
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode)
		versions := make([]string, 0, len(rsp.Result.Versions))
		for _, v := range rsp.Result.Versions {
			versions = append(versions, v.Version)
		}
		require.ElementsMatch(t, []string{"v0alpha1", "v1beta1"}, versions)
		require.Equal(t, "v1beta1", rsp.Result.PreferredVersion.Version)
	})

	t.Run("an annotation created in v0alpha1 is read and updated in v1beta1", func(t *testing.T) {
		created, err := v0Client.Create(ctx, newAnnotation("created in v0alpha1", "versions"), metav1.CreateOptions{})
		require.NoError(t, err)

		fetched, err := v1Client.Get(ctx, created.GetName(), metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, v1beta1APIVersion, fetched.GetAPIVersion())
		tags, _, _ := unstructured.NestedStringSlice(fetched.Object, "spec", "tags")
		require.Equal(t, []string{"versions"}, tags)

		require.NoError(t, unstructured.SetNestedField(fetched.Object, "updated in v1beta1", "spec", "text"))
		updated, err := v1Client.Update(ctx, fetched, metav1.UpdateOptions{})
		require.NoError(t, err)
		require.Equal(t, v1beta1APIVersion, updated.GetAPIVersion())

		refetched, err := v0Client.Get(ctx, created.GetName(), metav1.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, "annotation.grafana.app/v0alpha1", refetched.GetAPIVersion())
		text, _, _ := unstructured.NestedString(refetched.Object, "spec", "text")
		require.Equal(t, "updated in v1beta1", text)
	})

	t.Run("an annotation created in v1beta1 is read in v0alpha1 and deleted in v1beta1", func(t *testing.T) {
		anno := newAnnotation("created in v1beta1")
		anno.SetAPIVersion(v1beta1APIVersion)
		created, err := v1Client.Create(ctx, anno, metav1.CreateOptions{})
		require.NoError(t, err)
		require.Equal(t, v1beta1APIVersion, created.GetAPIVersion())

		fetched, err := v0Client.Get(ctx, created.GetName(), metav1.GetOptions{})
		require.NoError(t, err)
		text, _, _ := unstructured.NestedString(fetched.Object, "spec", "text")
		require.Equal(t, "created in v1beta1", text)

		require.NoError(t, v1Client.Delete(ctx, created.GetName(), metav1.DeleteOptions{}))
		_, err = v0Client.Get(ctx, created.GetName(), metav1.GetOptions{})
		require.Error(t, err)
	})

	t.Run("lists in v1beta1 with a field selector", func(t *testing.T) {
		created, err := v0Client.Create(ctx, newAnnotation("listed in v1beta1"), metav1.CreateOptions{})
		require.NoError(t, err)
		start, _, _ := unstructured.NestedInt64(created.Object, "spec", "time")

		list, err := v1Client.List(ctx, metav1.ListOptions{FieldSelector: fmt.Sprintf("spec.time=%d", start)})
		require.NoError(t, err)
		require.Equal(t, v1beta1APIVersion, list.GetAPIVersion())
		names := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			names = append(names, item.GetName())
		}
		require.Contains(t, names, created.GetName())
	})

	t.Run("serves the custom routes", func(t *testing.T) {
		_, err := v0Client.Create(ctx, newAnnotation("for v1beta1 routes", "v1beta1-route"), metav1.CreateOptions{})
		require.NoError(t, err)

		search := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
			User: helper.Org1.Admin,
			Path: basePath + "/search?tag=v1beta1-route",
		}, &annotationv1beta1.AnnotationList{})
		require.Equal(t, http.StatusOK, search.Response.StatusCode)
		require.Len(t, search.Result.Items, 1)
		require.Equal(t, "for v1beta1 routes", search.Result.Items[0].Spec.Text)

		tags := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
			User: helper.Org1.Admin,
			Path: basePath + "/tags?prefix=v1beta1-route",
		}, &annotationReg.TagResponse{})
		require.Equal(t, http.StatusOK, tags.Response.StatusCode)
		require.Equal(t, []annotationReg.TagItem{{Tag: "v1beta1-route", Count: 1}}, tags.Result.Tags)

		graphite := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
			User:   helper.Org1.Admin,
			Method: http.MethodPost,
			Path:   basePath + "/graphite",
			Body:   []byte(`{"what":"deployment","tags":["release"]}`),
		}, &annotationv1beta1.Annotation{})
		require.Equal(t, http.StatusOK, graphite.Response.StatusCode)
		require.Equal(t, v1beta1APIVersion, graphite.Result.APIVersion)
		require.Equal(t, "deployment", graphite.Result.Spec.Text)
	})
}
