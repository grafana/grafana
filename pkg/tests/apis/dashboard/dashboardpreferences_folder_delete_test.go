package dashboards

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"

	foldersV1 "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/db"
	iamapi "github.com/grafana/grafana/pkg/registry/apis/iam"
	apirequest "github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationDashboardPreferencesFolderDelete(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	helper := newDashboardEnvironment(t, apiserver.Options{
		FeatureFlags: []string{featuremgmt.FlagGrafanaDashboardPreferences, featuremgmt.FlagKubernetesFolderCascadeDelete},
		Configure: func(cfg *setting.Cfg) {
			cfg.Raw.Section("authorization").Key("cache_ttl").SetValue("0")
		},
	}).withSecondOrg(t)

	ctx := t.Context()
	admin := dashboardPreferencesClient(t, helper, helper.Org1.Admin)
	adminFolders := dashboardPreferencesFolderClient(t, helper, helper.Org1.Admin)

	t.Run("a k8s delete of an empty folder deletes its folder tier", func(t *testing.T) {
		uid := createDashboardPreferencesFolder(t, ctx, helper, "pfd plain")
		putFolderDashboardPreferences(t, ctx, admin, uid)

		require.NoError(t, adminFolders.Delete(ctx, uid, metav1.DeleteOptions{}))

		require.False(t, dashboardPreferencesStored(t, ctx, helper, "folder-"+uid))
	})

	t.Run("a folder editor who is not a folder admin deletes the folder and its tier", func(t *testing.T) {
		createPreferencesLegacyFolder(t, helper, helper.Org1.Admin, map[string]any{"uid": "pfd-e", "title": "pfd-e"})
		putFolderDashboardPreferences(t, ctx, admin, "pfd-e")

		require.NoError(t, dashboardPreferencesFolderClient(t, helper, helper.Org1.Editor).Delete(ctx, "pfd-e", metav1.DeleteOptions{}))

		require.False(t, dashboardPreferencesStored(t, ctx, helper, "folder-pfd-e"))
	})

	t.Run("a k8s delete in another org deletes only that org's folder tier", func(t *testing.T) {
		createPreferencesLegacyFolder(t, helper, helper.Org1.Admin, map[string]any{"uid": "pfd-b", "title": "pfd-b"})
		createPreferencesLegacyFolder(t, helper, helper.OrgB.Admin, map[string]any{"uid": "pfd-b", "title": "pfd-b"})
		putFolderDashboardPreferences(t, ctx, admin, "pfd-b")
		putFolderDashboardPreferences(t, ctx, dashboardPreferencesClient(t, helper, helper.OrgB.Admin), "pfd-b")

		require.NoError(t, dashboardPreferencesFolderClient(t, helper, helper.OrgB.Admin).Delete(ctx, "pfd-b", metav1.DeleteOptions{}))

		require.False(t, dashboardPreferencesStoredInOrg(t, ctx, helper, helper.OrgB.OrgID, "folder-pfd-b"))
		_, err := adminFolders.Get(ctx, "pfd-b", metav1.GetOptions{})
		require.NoError(t, err)
		require.True(t, dashboardPreferencesStored(t, ctx, helper, "folder-pfd-b"))
	})
}

func TestIntegrationDashboardPreferencesFolderDeleteCollection(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	// The folder API serves deletecollection only without the legacy folder permission wrapper, which
	// the resource permissions API replaces.
	helper := newDashboardEnvironment(t, apiserver.Options{
		FeatureFlags: []string{featuremgmt.FlagGrafanaDashboardPreferences},
		Configure: func(cfg *setting.Cfg) {
			cfg.Raw.Section("iam").Key("api").SetValue(string(iamapi.APIResourcePermissions))
			cfg.Raw.Section("authorization").Key("cache_ttl").SetValue("0")
		},
	})

	ctx := t.Context()
	admin := dashboardPreferencesClient(t, helper, helper.Org1.Admin)
	adminFolders := dashboardPreferencesFolderClient(t, helper, helper.Org1.Admin)

	t.Run("a collection delete deletes the folder tier of each folder it deletes", func(t *testing.T) {
		uid := createDashboardPreferencesFolder(t, ctx, helper, "pfd collection")
		keep := createDashboardPreferencesFolder(t, ctx, helper, "pfd collection keep")
		putFolderDashboardPreferences(t, ctx, admin, uid)
		putFolderDashboardPreferences(t, ctx, admin, keep)

		require.NoError(t, adminFolders.DeleteCollection(ctx, metav1.DeleteOptions{}, metav1.ListOptions{FieldSelector: "metadata.name=" + uid}))

		_, err := adminFolders.Get(ctx, uid, metav1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "expected NotFound, got %v", err)
		require.False(t, dashboardPreferencesStored(t, ctx, helper, "folder-"+uid))
		_, err = adminFolders.Get(ctx, keep, metav1.GetOptions{})
		require.NoError(t, err)
		require.True(t, dashboardPreferencesStored(t, ctx, helper, "folder-"+keep))
	})
}

func TestIntegrationDashboardPreferencesFolderDeleteSubtree(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	if !db.IsTestDbSQLite() {
		t.Skip("test only on sqlite for now")
	}

	helper := newDashboardEnvironment(t, apiserver.Options{
		FeatureFlags: []string{featuremgmt.FlagGrafanaDashboardPreferences, featuremgmt.FlagKubernetesFolderCascadeDelete},
		Configure: func(cfg *setting.Cfg) {
			cfg.Raw.Section("authorization").Key("cache_ttl").SetValue("0")
		},
	}).withSecondOrg(t)

	ctx := t.Context()
	admin := dashboardPreferencesClient(t, helper, helper.Org1.Admin)
	adminFolders := dashboardPreferencesFolderClient(t, helper, helper.Org1.Admin)
	zero := int64(0)

	// createSubtree creates prefix-parent, prefix-child and prefix-grandchild nested in that order,
	// plus the root folder prefix-keep, each with its folder tier, and returns the subtree's UIDs.
	createSubtree := func(t *testing.T, prefix string) []string {
		t.Helper()
		parent, child, grandchild, keep := prefix+"-parent", prefix+"-child", prefix+"-grandchild", prefix+"-keep"
		createPreferencesLegacyFolder(t, helper, helper.Org1.Admin, map[string]any{"uid": parent, "title": parent})
		createPreferencesLegacyFolder(t, helper, helper.Org1.Admin, map[string]any{"uid": child, "title": child, "parentUid": parent})
		createPreferencesLegacyFolder(t, helper, helper.Org1.Admin, map[string]any{"uid": grandchild, "title": grandchild, "parentUid": child})
		createPreferencesLegacyFolder(t, helper, helper.Org1.Admin, map[string]any{"uid": keep, "title": keep})
		for _, uid := range []string{parent, child, grandchild, keep} {
			putFolderDashboardPreferences(t, ctx, admin, uid)
		}
		return []string{parent, child, grandchild}
	}

	t.Run("a legacy delete deletes the folder tier of every folder in the subtree", func(t *testing.T) {
		subtree := createSubtree(t, "pfd-l")

		rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
			User:   helper.Org1.Admin,
			Method: http.MethodDelete,
			Path:   "/api/folders/pfd-l-parent",
		}, &map[string]any{})
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode, "DELETE /api/folders/pfd-l-parent: %s", rsp.Body)

		for _, uid := range subtree {
			require.False(t, dashboardPreferencesStored(t, ctx, helper, "folder-"+uid), "folder-%s", uid)
		}
		require.True(t, dashboardPreferencesStored(t, ctx, helper, "folder-pfd-l-keep"))
	})

	t.Run("a forced cascade delete deletes the folder tier of every folder in the subtree", func(t *testing.T) {
		subtree := createSubtree(t, "pfd-c")

		require.NoError(t, adminFolders.Delete(ctx, "pfd-c-parent", metav1.DeleteOptions{GracePeriodSeconds: &zero}))

		for _, uid := range subtree {
			require.False(t, dashboardPreferencesStored(t, ctx, helper, "folder-"+uid), "folder-%s", uid)
		}
		require.True(t, dashboardPreferencesStored(t, ctx, helper, "folder-pfd-c-keep"))
	})

	orgBAdmin := dashboardPreferencesClient(t, helper, helper.OrgB.Admin)
	// createOrgBSubtree creates prefix-parent with prefix-child in it in org B, and a folder
	// prefix-parent in org 1, each with its folder tier, and returns org B's UIDs.
	createOrgBSubtree := func(t *testing.T, prefix string) []string {
		t.Helper()
		parent, child := prefix+"-parent", prefix+"-child"
		createPreferencesLegacyFolder(t, helper, helper.Org1.Admin, map[string]any{"uid": parent, "title": parent})
		putFolderDashboardPreferences(t, ctx, admin, parent)
		createPreferencesLegacyFolder(t, helper, helper.OrgB.Admin, map[string]any{"uid": parent, "title": parent})
		createPreferencesLegacyFolder(t, helper, helper.OrgB.Admin, map[string]any{"uid": child, "title": child, "parentUid": parent})
		for _, uid := range []string{parent, child} {
			putFolderDashboardPreferences(t, ctx, orgBAdmin, uid)
		}
		return []string{parent, child}
	}
	// requireOnlyOrgBTiersGone checks that org B's subtree tiers are gone and that org 1's same-named
	// folder and tier remain.
	requireOnlyOrgBTiersGone := func(t *testing.T, subtree []string) {
		t.Helper()
		for _, uid := range subtree {
			require.False(t, dashboardPreferencesStoredInOrg(t, ctx, helper, helper.OrgB.OrgID, "folder-"+uid), "org B folder-%s", uid)
		}
		_, err := adminFolders.Get(ctx, subtree[0], metav1.GetOptions{})
		require.NoError(t, err)
		require.True(t, dashboardPreferencesStored(t, ctx, helper, "folder-"+subtree[0]))
	}

	t.Run("a legacy delete in another org deletes only that org's folder tiers", func(t *testing.T) {
		subtree := createOrgBSubtree(t, "pfd-lb")

		rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
			User:   helper.OrgB.Admin,
			Method: http.MethodDelete,
			Path:   "/api/folders/pfd-lb-parent",
		}, &map[string]any{})
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode, "DELETE /api/folders/pfd-lb-parent: %s", rsp.Body)

		requireOnlyOrgBTiersGone(t, subtree)
	})

	t.Run("a forced cascade delete in another org deletes only that org's folder tiers", func(t *testing.T) {
		subtree := createOrgBSubtree(t, "pfd-cb")

		require.NoError(t, dashboardPreferencesFolderClient(t, helper, helper.OrgB.Admin).Delete(ctx, "pfd-cb-parent", metav1.DeleteOptions{GracePeriodSeconds: &zero}))

		requireOnlyOrgBTiersGone(t, subtree)
	})
}

func TestIntegrationDashboardPreferencesFolderDeleteFinalizer(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	if !db.IsTestDbSQLite() {
		t.Skip("test only on sqlite for now")
	}

	helper := newDashboardEnvironment(t, apiserver.Options{
		FeatureFlags: []string{featuremgmt.FlagGrafanaDashboardPreferences, featuremgmt.FlagFolderAsyncCascadeDeleteThroughController},
	})

	ctx := t.Context()
	admin := dashboardPreferencesClient(t, helper, helper.Org1.Admin)
	adminFolders := dashboardPreferencesFolderClient(t, helper, helper.Org1.Admin)
	dropFinalizers := []byte(`{"metadata":{"finalizers":null}}`)

	t.Run("a terminating folder keeps its tier and the release deletes it", func(t *testing.T) {
		uid := createDashboardPreferencesFolder(t, ctx, helper, "pfd finalizer")
		putFolderDashboardPreferences(t, ctx, admin, uid)

		require.NoError(t, adminFolders.Delete(ctx, uid, metav1.DeleteOptions{}))
		terminating, err := adminFolders.Get(ctx, uid, metav1.GetOptions{})
		require.NoError(t, err)
		require.NotNil(t, terminating.GetDeletionTimestamp())
		require.True(t, dashboardPreferencesStored(t, ctx, helper, "folder-"+uid))

		_, err = adminFolders.Patch(ctx, uid, types.MergePatchType, dropFinalizers, metav1.PatchOptions{})
		require.NoError(t, err)

		_, err = adminFolders.Get(ctx, uid, metav1.GetOptions{})
		require.True(t, apierrors.IsNotFound(err), "expected NotFound, got %v", err)
		require.False(t, dashboardPreferencesStored(t, ctx, helper, "folder-"+uid))
	})
}

func TestIntegrationDashboardPreferencesFolderDeleteFlagDisabled(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	helper := newDashboardEnvironment(t, apiserver.Options{})

	ctx := t.Context()

	t.Run("a legacy delete deletes a leftover tier", func(t *testing.T) {
		createPreferencesLegacyFolder(t, helper, helper.Org1.Admin, map[string]any{"uid": "pfd-off-l", "title": "pfd-off-l"})
		storeDashboardPreferences(t, ctx, helper, "folder-pfd-off-l")

		rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
			User:   helper.Org1.Admin,
			Method: http.MethodDelete,
			Path:   "/api/folders/pfd-off-l",
		}, &map[string]any{})
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode, "DELETE /api/folders/pfd-off-l: %s", rsp.Body)

		require.False(t, dashboardPreferencesStored(t, ctx, helper, "folder-pfd-off-l"))
	})

	t.Run("a k8s delete deletes a leftover tier", func(t *testing.T) {
		uid := createDashboardPreferencesFolder(t, ctx, helper, "pfd off k8s")
		storeDashboardPreferences(t, ctx, helper, "folder-"+uid)

		require.NoError(t, dashboardPreferencesFolderClient(t, helper, helper.Org1.Admin).Delete(ctx, uid, metav1.DeleteOptions{}))

		require.False(t, dashboardPreferencesStored(t, ctx, helper, "folder-"+uid))
	})
}

func dashboardPreferencesFolderClient(t *testing.T, helper *dashboardEnvironment, user apiserver.User) dynamic.ResourceInterface {
	return helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User: user,
		GVR:  foldersV1.FolderResourceInfo.GroupVersionResource(),
	})
}

func putFolderDashboardPreferences(t *testing.T, ctx context.Context, admin dynamic.ResourceInterface, folderUID string) {
	t.Helper()
	_, err := admin.Update(ctx, buildDashboardPreferencesObject(t, "folder-"+folderUID, preloadDashboardPreferencesSpec()), metav1.UpdateOptions{})
	require.NoError(t, err)
}

func dashboardPreferencesKey(helper *dashboardEnvironment, orgID int64, name string) *resourcepb.ResourceKey {
	return &resourcepb.ResourceKey{
		Namespace: apirequest.GetNamespaceMapper(helper.Cfg)(orgID),
		Group:     "dashboard.grafana.app",
		Resource:  "dashboardpreferences",
		Name:      name,
	}
}

// storeDashboardPreferences writes a tier straight to storage as the service identity, the only way to have one while the flag is off.
func storeDashboardPreferences(t *testing.T, ctx context.Context, helper *dashboardEnvironment, name string) {
	t.Helper()
	serviceCtx, _ := identity.WithServiceIdentity(ctx, helper.Org1.OrgID)
	obj := buildDashboardPreferencesObject(t, name, preloadDashboardPreferencesSpec())
	obj.SetNamespace(apirequest.GetNamespaceMapper(helper.Cfg)(helper.Org1.OrgID))
	value, err := json.Marshal(obj.Object)
	require.NoError(t, err)
	_, err = helper.ResourceClient.Create(serviceCtx, &resourcepb.CreateRequest{
		Key:   dashboardPreferencesKey(helper, helper.Org1.OrgID, name),
		Value: value,
	})
	require.NoError(t, err)
}

// dashboardPreferencesStored reports whether name is stored in org 1.
func dashboardPreferencesStored(t *testing.T, ctx context.Context, helper *dashboardEnvironment, name string) bool {
	t.Helper()
	return dashboardPreferencesStoredInOrg(t, ctx, helper, helper.Org1.OrgID, name)
}

// dashboardPreferencesStoredInOrg reads storage as the service identity, so the folder the tier names need not exist.
func dashboardPreferencesStoredInOrg(t *testing.T, ctx context.Context, helper *dashboardEnvironment, orgID int64, name string) bool {
	t.Helper()
	serviceCtx, _ := identity.WithServiceIdentity(ctx, orgID)
	_, err := helper.ResourceClient.Read(serviceCtx, &resourcepb.ReadRequest{Key: dashboardPreferencesKey(helper, orgID, name)})
	if err == nil {
		return true
	}
	if resource.AsErrorResult(err).Code == http.StatusNotFound {
		return false
	}
	require.NoError(t, err)
	return false
}

func createPreferencesLegacyFolder(t *testing.T, helper *dashboardEnvironment, caller apiserver.User, payload map[string]any) {
	t.Helper()
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User: caller, Method: http.MethodPost, Path: "/api/folders", Body: body,
	}, &struct{}{})
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode, string(rsp.Body))
}
