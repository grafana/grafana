package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"

	dashboardV0 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v0alpha1"
	"github.com/grafana/grafana/pkg/api/dtos"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	apirequest "github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/libraryelements"
	"github.com/grafana/grafana/pkg/services/libraryelements/model"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func runLibraryPanelFeatureModes(t *testing.T, run func(*testing.T, func(*setting.Cfg))) {
	t.Helper()
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("%s=%t", featuremgmt.FlagAuthzUseLegacyCheck, enabled), func(t *testing.T) {
			t.Parallel()
			run(t, func(cfg *setting.Cfg) {
				cfg.Raw.Section("feature_toggles").Key(featuremgmt.FlagAuthzUseLegacyCheck).SetValue(strconv.FormatBool(enabled))
			})
		})
	}
}

func TestIntegrationLibraryPanelScopePermissions(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runLibraryPanelFeatureModes(t, testIntegrationLibraryPanelScopePermissions)
}

func TestIntegrationLibraryPanelConnections(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runLibraryPanelFeatureModes(t, testIntegrationLibraryPanelConnections)
}

func TestIntegrationLibraryElementPermissions(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runLibraryPanelFeatureModes(t, testIntegrationLibraryElementPermissions)
}

func TestIntegrationLibraryElementLegacyAPIThroughK8s(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runLibraryPanelFeatureModes(t, testIntegrationLibraryElementLegacyAPIThroughK8s)
}

func TestIntegrationLibraryPanelPreservesStatusMissingInUnifiedStorage(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runLibraryPanelFeatureModes(t, testIntegrationLibraryPanelPreservesStatusMissingInUnifiedStorage)
}

func TestIntegrationLibraryPanelStorageModesEnforceWritePermissions(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runLibraryPanelFeatureModes(t, testIntegrationLibraryPanelStorageModesEnforceWritePermissions)
}

func TestIntegrationLibraryPanelMode1PreservesSQLIDInUnifiedStorage(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runLibraryPanelFeatureModes(t, testIntegrationLibraryPanelMode1PreservesSQLIDInUnifiedStorage)
}

func TestIntegrationLibraryPanelMode5SupportsAdvertisedPatchTypes(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runLibraryPanelFeatureModes(t, testIntegrationLibraryPanelMode5SupportsAdvertisedPatchTypes)
}

func TestIntegrationLibraryPanelConnectionsWithFolderAccess(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runLibraryPanelFeatureModes(t, testIntegrationLibraryPanelConnectionsWithFolderAccess)
}

func TestIntegrationLibraryElementFolderHierarchy(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()
	runLibraryPanelFeatureModes(t, testIntegrationLibraryElementFolderHierarchy)
}

func testIntegrationLibraryPanelScopePermissions(t *testing.T, configure func(*setting.Cfg)) {
	testutil.SkipIntegrationTestInShortMode(t)

	modes := []grafanarest.DualWriterMode{grafanarest.Mode0, grafanarest.Mode5}
	if strings.HasSuffix(t.Name(), "=true") {
		// Mode 5 scope permissions are not supported by LegacyCheck yet.
		modes = []grafanarest.DualWriterMode{grafanarest.Mode0}
	}

	for _, mode := range modes {
		t.Run(fmt.Sprintf("storage mode %d", mode), func(t *testing.T) {
			helper := newDashboardTestEnv(t, apiserver.Options{
				FeatureFlags: []string{featuremgmt.FlagLibraryelementsKubernetesLibraryPanels},
				Configure: func(cfg *setting.Cfg) {
					configure(cfg)
					cfg.Raw.Section("authorization").Key("cache_ttl").SetValue("0")
					cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
						"librarypanels.dashboard.grafana.app": {DualWriterMode: mode},
					}
				},
			})
			ctx := createTestContext(t, helper, helper.Org1)
			allowedFolder, err := createFolder(t, helper, ctx.AdminUser, "Allowed panels")
			require.NoError(t, err)

			deniedFolder, err := createFolder(t, helper, ctx.AdminUser, "Denied panels")
			require.NoError(t, err)

			panel, err := createLibraryElement(t, ctx, ctx.AdminUser, "Allowed panel", allowedFolder.UID)
			require.NoError(t, err)

			other, err := createLibraryElement(t, ctx, ctx.AdminUser, "Other panel", deniedFolder.UID)
			require.NoError(t, err)

			cases := []struct {
				name     string
				resource string
				uid      string
			}{
				{
					name:     "direct panel grant",
					resource: libraryelements.ScopeLibraryPanelsRoot,
					uid:      panel,
				},
				{
					name:     "folder grant",
					resource: folder.ScopeFoldersRoot,
					uid:      allowedFolder.UID,
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					grant := resourcepermissions.SetResourcePermissionCommand{
						Actions:           []string{libraryelements.ActionLibraryPanelsRead},
						Resource:          tc.resource,
						ResourceAttribute: "uid",
						ResourceID:        tc.uid,
					}
					caller := helper.createUser(t,
						fmt.Sprintf("panel-reader-%s", tc.resource),
						org.RoleNone,
						[]resourcepermissions.SetResourcePermissionCommand{grant},
					)

					readCases := []struct {
						uid        string
						wantStatus int
					}{
						{uid: panel, wantStatus: http.StatusOK},
						{uid: other, wantStatus: http.StatusForbidden},
						{uid: panel, wantStatus: http.StatusOK},
					}

					for _, read := range readCases {
						requireLibraryPanelRead(t, helper, caller, read.uid, read.wantStatus)
					}

					requireLibraryPanelWritesDenied(t, helper, caller, ctx.AdminUser, panel)

					grant.Actions = nil
					helper.SetPermissions(t, caller, []resourcepermissions.SetResourcePermissionCommand{grant})

					reload := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
						User: caller,
						Path: "/api/access-control/user/permissions?reloadcache=true",
					}, &map[string]interface{}{})
					require.Equal(t, http.StatusOK, reload.Response.StatusCode)

					requireLibraryPanelRead(t, helper, caller, panel, http.StatusForbidden)
				})
			}
		})
	}
}

// this tests the /api path still, but behind the scenes is using search to get the library connections
// as in modes 4+, the connections are found via searching dashboards for the reference of the library panel
//
// it also ensures we create the connection in modes 0-2 if a dashboard v1 is created with a reference
func testIntegrationLibraryPanelConnections(t *testing.T, configure func(*setting.Cfg)) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := newDashboardTestEnv(t, apiserver.Options{
		FeatureFlags: []string{
			featuremgmt.FlagLibraryelementsKubernetesLibraryPanels,
		},
		Configure: func(cfg *setting.Cfg) {
			configure(cfg)
		},
	})
	ctx := createTestContext(t, helper, helper.Org1)
	adminClient := getResourceClient(t, ctx.Helper, ctx.AdminUser, getDashboardGVR())

	// create the library element first
	libraryElement := map[string]interface{}{
		"kind": 1,
		"name": "Test Library Panel",
		"model": map[string]interface{}{
			"type":  "timeseries",
			"title": "Test Library Panel",
		},
	}
	libraryElementURL := "/api/library-elements"
	libraryElementData, err := postHelper(t, &ctx, libraryElementURL, libraryElement, ctx.AdminUser)
	require.NoError(t, err)
	require.NotNil(t, libraryElementData)
	data := libraryElementData["result"].(map[string]interface{})
	uid := data["uid"].(string)
	require.NotEmpty(t, uid)

	// then reference the library element in the dashboard
	dashboard := createDashboardObject(t, "Library Panel Test", "", 1)
	dashboard.Object["spec"].(map[string]interface{})["panels"] = []interface{}{
		map[string]interface{}{
			"id":    1,
			"title": "Library Panel",
			"type":  "library-panel-ref",
			"libraryPanel": map[string]interface{}{
				"uid":  uid,
				"name": "Test Library Panel",
			},
		},
	}

	createdDash, err := adminClient.Create(t.Context(), dashboard, v1.CreateOptions{})
	require.NoError(t, err)
	require.NotNil(t, createdDash)

	// should have created a library panel connection
	connectionsURL := fmt.Sprintf("/api/library-elements/%s/connections", uid)
	connectionsData, err := getDashboardViaHTTP(t, &ctx, connectionsURL, ctx.AdminUser)
	require.NoError(t, err)
	require.NotNil(t, connectionsData)
	connections := connectionsData["result"].([]interface{})
	require.Len(t, connections, 1)

	// The legacy API must not delete a panel while a dashboard still references
	// it, even when the operation is routed through unified storage.
	deleteResp := apiserver.DoRequest(t, ctx.Helper.Environment, apiserver.RequestParams{
		User:   ctx.AdminUser,
		Method: http.MethodDelete,
		Path:   fmt.Sprintf("/api/library-elements/%s", uid),
	}, &struct{}{})
	require.Equal(t, http.StatusForbidden, deleteResp.Response.StatusCode)
	var deleteError map[string]interface{}
	require.NoError(t, json.Unmarshal(deleteResp.Body, &deleteError))
	require.Equal(t, model.ErrLibraryElementHasConnections.Error(), deleteError["message"])

	stillExists, err := getDashboardViaHTTP(t, &ctx, fmt.Sprintf("/api/library-elements/%s", uid), ctx.AdminUser)
	require.NoError(t, err)
	require.Equal(t, uid, stillExists["result"].(map[string]interface{})["uid"])
}

// this tests the /apis path to ensure authorization is being enforced. /api integration tests are within the service package
// only works in modes 0-2 because the library element is created through the /api path
func testIntegrationLibraryElementPermissions(t *testing.T, configure func(*setting.Cfg)) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := newDashboardTestEnv(t, apiserver.Options{
		FeatureFlags: []string{
			featuremgmt.FlagLibraryelementsKubernetesLibraryPanels,
		},
		Configure: func(cfg *setting.Cfg) {
			configure(cfg)
		},
	}).withSecondOrg(t)
	ctx := createTestContext(t, helper, helper.Org1)

	t.Run("Library element authorization tests", func(t *testing.T) {
		runLibraryElementAuthorizationTests(t, ctx)
	})

	t.Run("Library element cross-organization tests", func(t *testing.T) {
		org2Ctx := createTestContext(t, helper, helper.OrgB)
		runLibraryElementCrossOrgTests(t, ctx, org2Ctx)
	})
}

func runLibraryElementAuthorizationTests(t *testing.T, ctx TestContext) {
	t.Helper()

	roles := []string{"Admin", "Editor", "Viewer"}

	for _, role := range roles {
		t.Run(role, func(t *testing.T) {
			var client dynamic.ResourceInterface
			switch role {
			case "Admin":
				client = getResourceClient(t, ctx.Helper, ctx.AdminUser, getLibraryElementGVR())
			case "Editor":
				client = getResourceClient(t, ctx.Helper, ctx.EditorUser, getLibraryElementGVR())
			case "Viewer":
				client = getResourceClient(t, ctx.Helper, ctx.ViewerUser, getLibraryElementGVR())
			}

			t.Run("library element viewing", func(t *testing.T) {
				uid, err := createLibraryElement(t, ctx, ctx.AdminUser, "Library Element for "+role+" to view", "")
				require.NoError(t, err)

				viewedLibElement, err := client.Get(t.Context(), uid, v1.GetOptions{})
				require.NoError(t, err, "All identities should be able to view library elements")
				require.NotNil(t, viewedLibElement)

				err = deleteLibraryElement(t, ctx, ctx.AdminUser, uid)
				require.NoError(t, err)
			})

			t.Run("library element listing", func(t *testing.T) {
				uid, err := createLibraryElement(t, ctx, ctx.AdminUser, "Library Element for "+role+" to list", "")
				require.NoError(t, err)

				listOpts := v1.ListOptions{}
				libElementList, err := client.List(t.Context(), listOpts)
				require.NoError(t, err, "All identities should be able to list library elements")
				require.NotNil(t, libElementList)
				require.Len(t, libElementList.Items, 1)
				require.Equal(t, uid, libElementList.Items[0].GetName())

				err = deleteLibraryElement(t, ctx, ctx.AdminUser, uid)
				require.NoError(t, err)
			})

			t.Run("library element in a folder only an admin can see", func(t *testing.T) {
				restrictedFolder, err := createFolder(t, ctx.Helper, ctx.AdminUser, "Restricted Folder for "+role)
				require.NoError(t, err)
				require.NotNil(t, restrictedFolder)
				uid, err := createLibraryElement(t, ctx, ctx.AdminUser, "Library Element in restricted folder", restrictedFolder.UID)
				require.NoError(t, err)
				setResourceUserPermission(t, ctx, ctx.AdminUser, false, restrictedFolder.UID, []ResourcePermissionSetting{})

				if role == "Admin" {
					_, err = client.Get(t.Context(), uid, v1.GetOptions{})
					require.NoError(t, err, "Admin should be able to access library element in restricted folder")
				} else {
					_, err = client.Get(t.Context(), uid, v1.GetOptions{})
					require.Error(t, err, "Should not be able to access library element in restricted folder")
				}

				err = deleteLibraryElement(t, ctx, ctx.AdminUser, uid)
				require.NoError(t, err)
			})
		})
	}
}

func runLibraryElementCrossOrgTests(t *testing.T, org1Ctx, org2Ctx TestContext) {
	// org1 trying to access org2
	org1CrossEditorClient := org2Ctx.Helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User:      org1Ctx.EditorUser,
		Namespace: apirequest.GetNamespaceMapper(org2Ctx.Helper.Cfg)(org2Ctx.OrgID),
		GVR:       getLibraryElementGVR(),
	})
	org1CrossViewerClient := org2Ctx.Helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User:      org1Ctx.ViewerUser,
		Namespace: apirequest.GetNamespaceMapper(org2Ctx.Helper.Cfg)(org2Ctx.OrgID),
		GVR:       getLibraryElementGVR(),
	})

	// org2 trying to access org1
	org2CrossEditorClient := org1Ctx.Helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User:      org2Ctx.EditorUser,
		Namespace: apirequest.GetNamespaceMapper(org1Ctx.Helper.Cfg)(org1Ctx.OrgID),
		GVR:       getLibraryElementGVR(),
	})
	org2CrossViewerClient := org1Ctx.Helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User:      org2Ctx.ViewerUser,
		Namespace: apirequest.GetNamespaceMapper(org1Ctx.Helper.Cfg)(org1Ctx.OrgID),
		GVR:       getLibraryElementGVR(),
	})

	t.Run("Cross-organization access", func(t *testing.T) {
		org1LibElementUID, err := createLibraryElement(t, org1Ctx, org1Ctx.AdminUser, "Org1 Library Element", "")
		require.NoError(t, err)

		org2LibElementUID, err := createLibraryElement(t, org2Ctx, org2Ctx.AdminUser, "Org2 Library Element", "")
		require.NoError(t, err)

		defer func() {
			err = deleteLibraryElement(t, org1Ctx, org1Ctx.AdminUser, org1LibElementUID)
			require.NoError(t, err)

			err = deleteLibraryElement(t, org2Ctx, org2Ctx.AdminUser, org2LibElementUID)
			require.NoError(t, err)
		}()

		testCrossOrgAccess := func(client dynamic.ResourceInterface, targetLibElementUID string, description string) {
			t.Run(description, func(t *testing.T) {
				_, err := client.Get(t.Context(), targetLibElementUID, v1.GetOptions{})
				require.Error(t, err, "Should not be able to access library element from another org")
			})
		}

		testCrossOrgAccess(org1CrossEditorClient, org2LibElementUID, "Org1 editor cannot access Org2 library element")
		testCrossOrgAccess(org1CrossViewerClient, org2LibElementUID, "Org1 viewer cannot access Org2 library element")

		testCrossOrgAccess(org2CrossEditorClient, org1LibElementUID, "Org2 editor cannot access Org1 library element")
		testCrossOrgAccess(org2CrossViewerClient, org1LibElementUID, "Org2 viewer cannot access Org1 library element")
	})
}

// exercises the legacy /api/library-elements surface while requests are routed through
// the k8s /apis endpoints, to ensure the responses keep the legacy contract
func testIntegrationLibraryElementLegacyAPIThroughK8s(t *testing.T, configure func(*setting.Cfg)) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := newDashboardTestEnv(t, apiserver.Options{
		FeatureFlags: []string{
			featuremgmt.FlagLibraryelementsKubernetesLibraryPanels,
		},
		Configure: func(cfg *setting.Cfg) {
			configure(cfg)
		},
	})
	ctx := createTestContext(t, helper, helper.Org1)

	legacyOnlyUIDBody, err := json.Marshal(map[string]interface{}{
		"kind": 1,
		"uid":  "Legacy_UID",
		"name": "Legacy-only UID",
		"model": map[string]interface{}{
			"type":  "text",
			"title": "Legacy-only UID",
		},
	})
	require.NoError(t, err)
	legacyOnlyUIDResp := apiserver.DoRequest(t, ctx.Helper.Environment, apiserver.RequestParams{
		User:   ctx.AdminUser,
		Method: http.MethodPost,
		Path:   "/api/library-elements",
		Body:   legacyOnlyUIDBody,
	}, &struct{}{})
	require.Equal(t, http.StatusBadRequest, legacyOnlyUIDResp.Response.StatusCode)
	var legacyOnlyUIDError map[string]interface{}
	require.NoError(t, json.Unmarshal(legacyOnlyUIDResp.Body, &legacyOnlyUIDError))
	require.Equal(t, model.ErrLibraryElementInvalidUID.Error(), legacyOnlyUIDError["message"])

	legacyFolderResponse := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User:   ctx.AdminUser,
		Method: http.MethodPost,
		Path:   "/api/folders",
		Body:   []byte(`{"title":"Legacy folder ID","uid":"legacy-folder-id"}`),
	}, &dtos.Folder{})
	require.Equal(t, http.StatusOK, legacyFolderResponse.Response.StatusCode)
	legacyFolder := legacyFolderResponse.Result
	require.NotNil(t, legacyFolder)
	require.NotZero(t, legacyFolder.ID) // nolint:staticcheck
	createdByFolderID, err := postHelper(t, &ctx, "/api/library-elements", map[string]interface{}{
		"kind":     1,
		"name":     "FolderIDPanel",
		"folderId": legacyFolder.ID, // nolint:staticcheck
		"model": map[string]interface{}{
			"type":  "text",
			"title": "Folder ID panel",
		},
	}, ctx.AdminUser)
	require.NoError(t, err)
	createdByFolderIDResult := createdByFolderID["result"].(map[string]interface{})
	require.Equal(t, legacyFolder.UID, createdByFolderIDResult["folderUid"])
	patchWithoutFolderBody, err := json.Marshal(map[string]interface{}{
		"kind":    1,
		"name":    "FolderIDPanelRenamed",
		"version": 1,
	})
	require.NoError(t, err)
	patchWithoutFolderResponse := apiserver.DoRequest(t, ctx.Helper.Environment, apiserver.RequestParams{
		User:   ctx.AdminUser,
		Method: http.MethodPatch,
		Path:   fmt.Sprintf("/api/library-elements/%s", createdByFolderIDResult["uid"]),
		Body:   patchWithoutFolderBody,
	}, &model.LibraryElementResponse{})
	require.Equal(t, http.StatusOK, patchWithoutFolderResponse.Response.StatusCode)
	require.Equal(t, legacyFolder.UID, patchWithoutFolderResponse.Result.Result.FolderUID)
	moveToRootBody, err := json.Marshal(map[string]interface{}{
		"folderUid": "",
		"kind":      1,
		"version":   2,
	})
	require.NoError(t, err)
	moveToRootResponse := apiserver.DoRequest(t, ctx.Helper.Environment, apiserver.RequestParams{
		User:   ctx.AdminUser,
		Method: http.MethodPatch,
		Path:   fmt.Sprintf("/api/library-elements/%s", createdByFolderIDResult["uid"]),
		Body:   moveToRootBody,
	}, &model.LibraryElementResponse{})
	require.Equal(t, http.StatusOK, moveToRootResponse.Response.StatusCode)
	require.Empty(t, moveToRootResponse.Result.Result.FolderUID)
	require.Empty(t, moveToRootResponse.Result.Result.Meta.FolderUID)
	require.NoError(t, deleteLibraryElement(t, ctx, ctx.AdminUser, createdByFolderIDResult["uid"].(string)))

	// create: the display title and properties without a typed spec field (e.g.
	// transformations) must survive the conversion round trip
	created, err := postHelper(t, &ctx, "/api/library-elements", map[string]interface{}{
		"kind":      1,
		"name":      "CRUDPanel",
		"folderUid": "",
		"model": map[string]interface{}{
			"type":            "text",
			"title":           "CRUD panel display title",
			"description":     "some description",
			"transformations": []interface{}{map[string]interface{}{"id": "reduce"}},
		},
	}, ctx.AdminUser)
	require.NoError(t, err)
	result := created["result"].(map[string]interface{})
	require.Empty(t, result["folderUid"])
	require.Empty(t, result["meta"].(map[string]interface{})["folderUid"])
	uid := result["uid"].(string)
	require.NotEmpty(t, uid)
	require.Equal(t, "CRUDPanel", result["name"])
	require.Equal(t, float64(1), result["version"])
	require.Equal(t, "General", result["meta"].(map[string]interface{})["folderName"])
	createdModel := result["model"].(map[string]interface{})
	require.Equal(t, "CRUD panel display title", createdModel["title"])
	require.Contains(t, createdModel, "transformations")
	require.Equal(t, "some description", createdModel["description"])

	// get by uid
	got, err := getDashboardViaHTTP(t, &ctx, fmt.Sprintf("/api/library-elements/%s", uid), ctx.AdminUser)
	require.NoError(t, err)
	gotResult := got["result"].(map[string]interface{})
	require.Equal(t, uid, gotResult["uid"])
	require.Empty(t, gotResult["folderUid"])
	require.Empty(t, gotResult["meta"].(map[string]interface{})["folderUid"])
	gotModel := gotResult["model"].(map[string]interface{})
	require.Equal(t, "CRUD panel display title", gotModel["title"])
	require.Contains(t, gotModel, "transformations")

	// get all, with and without a matching search string
	all, err := getDashboardViaHTTP(t, &ctx, "/api/library-elements", ctx.AdminUser)
	require.NoError(t, err)
	require.Equal(t, float64(1), all["result"].(map[string]interface{})["totalCount"])
	require.Len(t, all["result"].(map[string]interface{})["elements"], 1)

	filtered, err := getDashboardViaHTTP(t, &ctx, "/api/library-elements?searchString=crudpanel", ctx.AdminUser)
	require.NoError(t, err)
	require.Equal(t, float64(1), filtered["result"].(map[string]interface{})["totalCount"])
	filteredPanel := filtered["result"].(map[string]interface{})["elements"].([]interface{})[0].(map[string]interface{})
	require.Empty(t, filteredPanel["folderUid"])
	require.Empty(t, filteredPanel["meta"].(map[string]interface{})["folderUid"])

	empty, err := getDashboardViaHTTP(t, &ctx, "/api/library-elements?searchString=doesnotmatch", ctx.AdminUser)
	require.NoError(t, err)
	require.Equal(t, float64(0), empty["result"].(map[string]interface{})["totalCount"])

	// get by name
	byName, err := getDashboardViaHTTP(t, &ctx, "/api/library-elements/name/CRUDPanel", ctx.AdminUser)
	require.NoError(t, err)
	require.Len(t, byName["result"], 1)

	// Legacy get-by-name distinguishes an absent name from an existing panel that
	// permission filtering hides: the former is 404, while the latter is a 200
	// response with an empty result array. Preserve that contract through /apis.
	restrictedFolder, err := createFolder(t, ctx.Helper, ctx.AdminUser, "Restricted by-name folder")
	require.NoError(t, err)
	restrictedUID, err := createLibraryElement(t, ctx, ctx.AdminUser, "RestrictedPanel", restrictedFolder.UID)
	require.NoError(t, err)
	setResourceUserPermission(t, ctx, ctx.AdminUser, false, restrictedFolder.UID, []ResourcePermissionSetting{})

	hiddenByName, err := getDashboardViaHTTP(t, &ctx, "/api/library-elements/name/RestrictedPanel", ctx.ViewerUser)
	require.NoError(t, err)
	require.Empty(t, hiddenByName["result"])

	missingByNameResp := apiserver.DoRequest(t, ctx.Helper.Environment, apiserver.RequestParams{
		User:   ctx.ViewerUser,
		Method: http.MethodGet,
		Path:   "/api/library-elements/name/DoesNotExist",
	}, &struct{}{})
	require.Equal(t, http.StatusNotFound, missingByNameResp.Response.StatusCode)
	require.NoError(t, deleteLibraryElement(t, ctx, ctx.AdminUser, restrictedUID))

	// patch with a stale version must fail the optimistic concurrency check
	staleBody, err := json.Marshal(map[string]interface{}{"kind": 1, "name": "CRUDPanelRenamed", "version": 99})
	require.NoError(t, err)
	staleResp := apiserver.DoRequest(t, ctx.Helper.Environment, apiserver.RequestParams{
		User:   ctx.AdminUser,
		Method: http.MethodPatch,
		Path:   fmt.Sprintf("/api/library-elements/%s", uid),
		Body:   staleBody,
	}, &struct{}{})
	require.Equal(t, http.StatusPreconditionFailed, staleResp.Response.StatusCode)

	// patch: rename keeps the model and bumps the version
	patchBody, err := json.Marshal(map[string]interface{}{"kind": 1, "name": "CRUDPanelRenamed", "version": 1})
	require.NoError(t, err)
	patchResp := apiserver.DoRequest(t, ctx.Helper.Environment, apiserver.RequestParams{
		User:   ctx.AdminUser,
		Method: http.MethodPatch,
		Path:   fmt.Sprintf("/api/library-elements/%s", uid),
		Body:   patchBody,
	}, &struct{}{})
	require.Equal(t, http.StatusOK, patchResp.Response.StatusCode)
	var patched map[string]interface{}
	require.NoError(t, json.Unmarshal(patchResp.Body, &patched))
	patchedResult := patched["result"].(map[string]interface{})
	require.Equal(t, "CRUDPanelRenamed", patchedResult["name"])
	require.Equal(t, float64(2), patchedResult["version"])
	patchedModel := patchedResult["model"].(map[string]interface{})
	require.Equal(t, "CRUD panel display title", patchedModel["title"])
	require.Contains(t, patchedModel, "transformations")

	// delete, then a get must return 404
	err = deleteLibraryElement(t, ctx, ctx.AdminUser, uid)
	require.NoError(t, err)
	getResp := apiserver.DoRequest(t, ctx.Helper.Environment, apiserver.RequestParams{
		User:   ctx.AdminUser,
		Method: http.MethodGet,
		Path:   fmt.Sprintf("/api/library-elements/%s", uid),
	}, &struct{}{})
	require.Equal(t, http.StatusNotFound, getResp.Response.StatusCode)
	var notFoundBody map[string]interface{}
	require.NoError(t, json.Unmarshal(getResp.Body, &notFoundBody))
	require.Equal(t, "library element could not be found", notFoundBody["message"])
}

func testIntegrationLibraryPanelPreservesStatusMissingInUnifiedStorage(t *testing.T, configure func(*setting.Cfg)) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := newLibraryPanelEnvironment(t, apiserver.Options{
		Configure: func(cfg *setting.Cfg) {
			configure(cfg)
			cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
				"librarypanels.dashboard.grafana.app": {DualWriterMode: grafanarest.Mode5},
			}
		},
	})
	client := helper.GetResourceClient(t, apiserver.ResourceClientArgs{User: helper.Org1.Admin, GVR: getLibraryElementGVR()})

	panel := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": dashboardV0.APIGroup + "/" + dashboardV0.VERSION,
		"kind":       "LibraryPanel",
		"metadata": map[string]interface{}{
			"name": "status-missing-panel",
		},
		"spec": map[string]interface{}{
			"type":        "text",
			"title":       "Status missing panel",
			"panelTitle":  "Panel title",
			"options":     map[string]interface{}{},
			"fieldConfig": map[string]interface{}{},
		},
		"status": map[string]interface{}{
			"missing": map[string]interface{}{
				"transformations": []interface{}{map[string]interface{}{"id": "reduce"}},
			},
		},
	}}

	created, err := client.Create(t.Context(), panel, v1.CreateOptions{})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = client.Delete(context.WithoutCancel(t.Context()), panel.GetName(), v1.DeleteOptions{})
	})
	missing, found, err := unstructured.NestedMap(created.Object, "status", "missing")
	require.NoError(t, err)
	require.True(t, found)
	require.Contains(t, missing, "transformations")

	require.NoError(t, unstructured.SetNestedField(created.Object, int64(100), "status", "missing", "maxDataPoints"))
	updated, err := client.Update(t.Context(), created, v1.UpdateOptions{})
	require.NoError(t, err)
	missing, found, err = unstructured.NestedMap(updated.Object, "status", "missing")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, int64(100), missing["maxDataPoints"])
}

func testIntegrationLibraryPanelMode1PreservesSQLIDInUnifiedStorage(t *testing.T, configure func(*setting.Cfg)) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := newLibraryPanelEnvironment(t, apiserver.Options{
		FeatureFlags: []string{
			featuremgmt.FlagLibraryelementsKubernetesLibraryPanels,
		},
		Configure: func(cfg *setting.Cfg) {
			configure(cfg)
			cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
				"librarypanels.dashboard.grafana.app": {DualWriterMode: grafanarest.Mode1},
			}
		},
	})
	body, err := json.Marshal(map[string]interface{}{
		"kind": 1,
		"name": "Mode 1 dual-write panel",
		"model": map[string]interface{}{
			"type":  "text",
			"title": "Mode 1 dual-write panel",
		},
	})
	require.NoError(t, err)
	created := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User: helper.Org1.Admin, Method: http.MethodPost, Path: "/api/library-elements", Body: body,
	}, &map[string]any{})
	require.Equal(t, http.StatusOK, created.Response.StatusCode, string(created.Body))
	require.NoError(t, err)
	result := (*created.Result)["result"].(map[string]interface{})
	uid := result["uid"].(string)
	sqlID := int64(result["id"].(float64))
	require.Positive(t, sqlID)

	svcCtx, _ := identity.WithServiceIdentity(t.Context(), helper.Org1.OrgID)
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		rsp, readErr := helper.ResourceClient.Read(svcCtx, &resourcepb.ReadRequest{Key: &resourcepb.ResourceKey{
			Namespace: apirequest.GetNamespaceMapper(helper.Cfg)(helper.Org1.OrgID),
			Group:     dashboardV0.APIGroup,
			Resource:  dashboardV0.LibraryPanelResourceInfo.GroupResource().Resource,
			Name:      uid,
		}})
		if !assert.NoError(c, readErr) || !assert.NotNil(c, rsp) {
			return
		}
		stored := &unstructured.Unstructured{}
		if !assert.NoError(c, stored.UnmarshalJSON(rsp.Value)) {
			return
		}
		meta, metaErr := utils.MetaAccessor(stored)
		if !assert.NoError(c, metaErr) {
			return
		}
		assert.Equal(c, sqlID, meta.GetDeprecatedInternalID()) //nolint:staticcheck
	}, 5*time.Second, 50*time.Millisecond)
}

func testIntegrationLibraryPanelStorageModesEnforceWritePermissions(t *testing.T, configure func(*setting.Cfg)) {
	// Regression guard for the authorization bypass reproduced on the combined
	// hosted POC: https://github.com/grafana/grafana/pull/130108#issuecomment-5189622165
	testutil.SkipIntegrationTestInShortMode(t)

	tests := []struct {
		name string
		mode grafanarest.DualWriterMode
	}{
		{name: "legacy", mode: grafanarest.Mode0},
		{name: "dual write (mode 1)", mode: grafanarest.Mode1},
		{name: "dual write (mode 2 compatibility)", mode: grafanarest.Mode2},
		{name: "dual write (mode 3 compatibility)", mode: grafanarest.Mode3},
		{name: "unified (mode 4 compatibility)", mode: grafanarest.Mode4},
		{name: "unified (mode 5)", mode: grafanarest.Mode5},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			helper := newDashboardTestEnv(t, apiserver.Options{
				Configure: func(cfg *setting.Cfg) {
					configure(cfg)
					cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
						"librarypanels.dashboard.grafana.app": {DualWriterMode: tt.mode},
					}
				},
			})
			ctx := createTestContext(t, helper, helper.Org1)
			adminClient := getResourceClient(t, ctx.Helper, ctx.AdminUser, getLibraryElementGVR())
			editorClient := getResourceClient(t, ctx.Helper, ctx.EditorUser, getLibraryElementGVR())
			viewerClient := getResourceClient(t, ctx.Helper, ctx.ViewerUser, getLibraryElementGVR())
			// Hosted storage-boundary regression: https://github.com/grafana/grafana/pull/130108#issuecomment-5192500857
			viewerServiceAccountClient := getServiceAccountResourceClient(t, ctx.Helper, ctx.ViewerServiceAccountToken, ctx.OrgID, getLibraryElementGVR())

			panel := &unstructured.Unstructured{Object: map[string]interface{}{
				"apiVersion": dashboardV0.APIGroup + "/" + dashboardV0.VERSION,
				"kind":       "LibraryPanel",
				"metadata": map[string]interface{}{
					"name": fmt.Sprintf("viewer-write-probe-%d", tt.mode),
				},
				"spec": map[string]interface{}{
					"type":        "text",
					"title":       "Viewer write probe",
					"panelTitle":  "Viewer write probe",
					"options":     map[string]interface{}{},
					"fieldConfig": map[string]interface{}{},
				},
			}}

			_, err := viewerClient.Create(t.Context(), panel.DeepCopy(), v1.CreateOptions{})
			require.True(t, apierrors.IsForbidden(err), "Viewer create must be forbidden, got %v", err)
			_, err = adminClient.Get(t.Context(), panel.GetName(), v1.GetOptions{})
			require.True(t, apierrors.IsNotFound(err), "Denied Viewer create unexpectedly persisted: %v", err)

			created, err := adminClient.Create(t.Context(), panel, v1.CreateOptions{})
			require.NoError(t, err)
			t.Cleanup(func() {
				_ = adminClient.Delete(context.WithoutCancel(t.Context()), panel.GetName(), v1.DeleteOptions{})
			})
			_, err = viewerClient.Get(t.Context(), panel.GetName(), v1.GetOptions{})
			require.NoError(t, err, "Viewer should retain read access")

			viewerUpdate := created.DeepCopy()
			require.NoError(t, unstructured.SetNestedField(viewerUpdate.Object, "Viewer must not update this", "spec", "description"))
			_, err = viewerClient.Update(t.Context(), viewerUpdate, v1.UpdateOptions{})
			require.True(t, apierrors.IsForbidden(err), "Viewer update must be forbidden, got %v", err)

			err = viewerClient.Delete(t.Context(), panel.GetName(), v1.DeleteOptions{})
			require.True(t, apierrors.IsForbidden(err), "Viewer delete must be forbidden, got %v", err)

			serviceAccountUpdate := created.DeepCopy()
			require.NoError(t, unstructured.SetNestedField(serviceAccountUpdate.Object, "Viewer service account must not update this", "spec", "description"))
			_, err = viewerServiceAccountClient.Update(t.Context(), serviceAccountUpdate, v1.UpdateOptions{})
			require.True(t, apierrors.IsForbidden(err), "Viewer service account update must be forbidden, got %v", err)

			err = viewerServiceAccountClient.Delete(t.Context(), panel.GetName(), v1.DeleteOptions{})
			require.True(t, apierrors.IsForbidden(err), "Viewer service account delete must be forbidden, got %v", err)

			unchanged, err := adminClient.Get(t.Context(), panel.GetName(), v1.GetOptions{})
			require.NoError(t, err)
			_, found, err := unstructured.NestedString(unchanged.Object, "spec", "description")
			require.NoError(t, err)
			require.False(t, found, "Viewer update unexpectedly persisted")

			editorUpdate := unchanged.DeepCopy()
			require.NoError(t, unstructured.SetNestedField(editorUpdate.Object, "Editor may update this", "spec", "description"))
			updated, err := editorClient.Update(t.Context(), editorUpdate, v1.UpdateOptions{})
			require.NoError(t, err)
			description, found, err := unstructured.NestedString(updated.Object, "spec", "description")
			require.NoError(t, err)
			require.True(t, found)
			require.Equal(t, "Editor may update this", description)

			// The legacy store does not implement dry-run, and dual-write dry-run
			// delegates only to unified storage. Verify dry-run where it is supported.
			if tt.mode >= grafanarest.Mode4 {
				require.NoError(t, editorClient.Delete(t.Context(), panel.GetName(), v1.DeleteOptions{DryRun: []string{v1.DryRunAll}}))
				_, err = adminClient.Get(t.Context(), panel.GetName(), v1.GetOptions{})
				require.NoError(t, err, "dry-run delete removed the panel")
			}

			require.NoError(t, editorClient.Delete(t.Context(), panel.GetName(), v1.DeleteOptions{}))
			_, err = adminClient.Get(t.Context(), panel.GetName(), v1.GetOptions{})
			require.True(t, apierrors.IsNotFound(err), "Editor delete did not remove the panel: %v", err)

			if tt.mode >= grafanarest.Mode4 {
				_, err = viewerClient.Update(t.Context(), panel.DeepCopy(), v1.UpdateOptions{})
				require.True(t, apierrors.IsForbidden(err), "Viewer create-on-update must be forbidden, got %v", err)
				_, err = adminClient.Get(t.Context(), panel.GetName(), v1.GetOptions{})
				require.True(t, apierrors.IsNotFound(err), "Denied Viewer create-on-update unexpectedly persisted: %v", err)

				_, err = adminClient.Update(t.Context(), panel.DeepCopy(), v1.UpdateOptions{})
				require.NoError(t, err, "Unified PUT should create a missing panel")
				_, err = adminClient.Get(t.Context(), panel.GetName(), v1.GetOptions{})
				require.NoError(t, err)
			}
		})
	}
}

func testIntegrationLibraryPanelMode5SupportsAdvertisedPatchTypes(t *testing.T, configure func(*setting.Cfg)) {
	testutil.SkipIntegrationTestInShortMode(t)

	helper := newLibraryPanelEnvironment(t, apiserver.Options{
		Configure: func(cfg *setting.Cfg) {
			configure(cfg)
			cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
				"librarypanels.dashboard.grafana.app": {DualWriterMode: grafanarest.Mode5},
			}
		},
	})
	client := helper.GetResourceClient(t, apiserver.ResourceClientArgs{User: helper.Org1.Admin, GVR: getLibraryElementGVR()})

	panel := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": dashboardV0.APIGroup + "/" + dashboardV0.VERSION,
		"kind":       "LibraryPanel",
		"metadata": map[string]interface{}{
			"name": "merge-patch-probe",
		},
		"spec": map[string]interface{}{
			"type":        "text",
			"title":       "Merge patch probe",
			"panelTitle":  "Merge patch probe",
			"options":     map[string]interface{}{},
			"fieldConfig": map[string]interface{}{},
		},
	}}

	_, err := client.Create(t.Context(), panel, v1.CreateOptions{})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = client.Delete(context.WithoutCancel(t.Context()), panel.GetName(), v1.DeleteOptions{})
	})

	patched, err := client.Patch(
		t.Context(),
		panel.GetName(),
		types.MergePatchType,
		[]byte(`{"spec":{"description":"Patched through the Kubernetes API"}}`),
		v1.PatchOptions{},
	)
	require.NoError(t, err)
	description, found, err := unstructured.NestedString(patched.Object, "spec", "description")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "Patched through the Kubernetes API", description)

	patched, err = client.Patch(
		t.Context(),
		panel.GetName(),
		types.JSONPatchType,
		[]byte(`[{"op":"replace","path":"/spec/description","value":"JSON patched through the Kubernetes API"}]`),
		v1.PatchOptions{},
	)
	require.NoError(t, err)
	description, found, err = unstructured.NestedString(patched.Object, "spec", "description")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "JSON patched through the Kubernetes API", description)
}

func getLibraryElementGVR() schema.GroupVersionResource {
	return schema.GroupVersionResource{
		Group:    dashboardV0.APIGroup,
		Version:  dashboardV0.VERSION,
		Resource: dashboardV0.LIBRARY_PANEL_RESOURCE,
	}
}

// currently through /api
func createLibraryElement(t *testing.T, ctx TestContext, user apiserver.User, title string, folderUID string) (string, error) {
	t.Helper()
	libraryElement := map[string]interface{}{
		"kind": 1,
		"name": title,
		"model": map[string]interface{}{
			"type":  "text",
			"title": title,
		},
	}
	if folderUID != "" {
		libraryElement["folderUid"] = folderUID
	}

	libraryElementURL := "/api/library-elements"
	libraryElementData, err := postHelper(t, &ctx, libraryElementURL, libraryElement, user)
	if err != nil {
		return "", err
	}

	require.NotNil(t, libraryElementData)
	data := libraryElementData["result"].(map[string]interface{})
	uidStr := data["uid"].(string)
	require.NotEmpty(t, uidStr)

	return uidStr, nil
}

// currently through /api
func deleteLibraryElement(t *testing.T, ctx TestContext, user apiserver.User, uid string) error {
	t.Helper()
	deleteURL := fmt.Sprintf("/api/library-elements/%s", uid)

	resp := apiserver.DoRequest(t, ctx.Helper.Environment, apiserver.RequestParams{
		User:   user,
		Method: http.MethodDelete,
		Path:   deleteURL,
	}, &struct{}{})

	if resp.Response.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to delete library element: %s", resp.Response.Status)
	}

	return nil
}

func testIntegrationLibraryPanelConnectionsWithFolderAccess(t *testing.T, configure func(*setting.Cfg)) {
	helper := newDashboardTestEnv(t, apiserver.Options{
		FeatureFlags: []string{
			featuremgmt.FlagLibraryelementsKubernetesLibraryPanels,
		},
		Configure: func(cfg *setting.Cfg) {
			configure(cfg)
		},
	})
	ctx := createTestContext(t, helper, helper.Org1)

	accessibleFolder, err := createFolder(t, ctx.Helper, ctx.AdminUser, "AccessibleFolder")
	require.NoError(t, err)
	require.NotNil(t, accessibleFolder)

	inaccessibleFolder, err := createFolder(t, ctx.Helper, ctx.AdminUser, "InAccessibleFolder")
	require.NoError(t, err)
	require.NotNil(t, inaccessibleFolder)

	setResourceUserPermission(t, ctx, ctx.AdminUser, false, accessibleFolder.UID, addUserPermission(t, nil, ctx.ViewerUser, ResourcePermissionLevelView))
	setResourceUserPermission(t, ctx, ctx.AdminUser, false, inaccessibleFolder.UID, []ResourcePermissionSetting{})

	libraryElement := map[string]interface{}{
		"kind":      1,
		"name":      "Accessible Library Panel",
		"folderUid": accessibleFolder.UID,
		"model": map[string]interface{}{
			"type":  "text",
			"title": "Accessible Library Panel",
		},
	}
	libraryElementURL := "/api/library-elements"
	libraryElementData, err := postHelper(t, &ctx, libraryElementURL, libraryElement, ctx.AdminUser)
	require.NoError(t, err)
	require.NotNil(t, libraryElementData)
	data := libraryElementData["result"].(map[string]interface{})
	uid := data["uid"].(string)
	require.NotEmpty(t, uid)

	dashInGeneral := createDashboardObject(t, "Dashboard in General", "", 1)
	dashInGeneral.Object["spec"].(map[string]interface{})["panels"] = []interface{}{
		map[string]interface{}{
			"id":    1,
			"title": "Library Panel",
			"type":  "library-panel-ref",
			"libraryPanel": map[string]interface{}{
				"uid":  uid,
				"name": "Accessible Library Panel",
			},
		},
	}
	adminClient := getResourceClient(t, ctx.Helper, ctx.AdminUser, getDashboardGVR())
	createdDashInGeneral, err := adminClient.Create(t.Context(), dashInGeneral, v1.CreateOptions{})
	require.NoError(t, err)
	require.NotNil(t, createdDashInGeneral)

	dashInAccessibleFolder := createDashboardObject(t, "Dashboard in Accessible Folder", accessibleFolder.UID, 1)
	dashInAccessibleFolder.Object["spec"].(map[string]interface{})["panels"] = []interface{}{
		map[string]interface{}{
			"id":    1,
			"title": "Library Panel",
			"type":  "library-panel-ref",
			"libraryPanel": map[string]interface{}{
				"uid":  uid,
				"name": "Accessible Library Panel",
			},
		},
	}
	createdDashInAccessible, err := adminClient.Create(t.Context(), dashInAccessibleFolder, v1.CreateOptions{})
	require.NoError(t, err)
	require.NotNil(t, createdDashInAccessible)

	dashInInaccessibleFolder := createDashboardObject(t, "Dashboard in Inaccessible Folder", inaccessibleFolder.UID, 1)
	dashInInaccessibleFolder.Object["spec"].(map[string]interface{})["panels"] = []interface{}{
		map[string]interface{}{
			"id":    1,
			"title": "Library Panel",
			"type":  "library-panel-ref",
			"libraryPanel": map[string]interface{}{
				"uid":  uid,
				"name": "Accessible Library Panel",
			},
		},
	}
	createdDashInInaccessible, err := adminClient.Create(t.Context(), dashInInaccessibleFolder, v1.CreateOptions{})
	require.NoError(t, err)
	require.NotNil(t, createdDashInInaccessible)

	connectionsURL := fmt.Sprintf("/api/library-elements/%s/connections", uid)
	connectionsData, err := getDashboardViaHTTP(t, &ctx, connectionsURL, ctx.AdminUser)
	require.NoError(t, err)
	require.NotNil(t, connectionsData)
	connections := connectionsData["result"].([]interface{})
	require.Len(t, connections, 3, "Admin should see all connections")
	connectionUIDs := make([]string, 0, len(connections))
	for _, conn := range connections {
		connMap := conn.(map[string]interface{})
		if connectionUID, ok := connMap["connectionUid"].(string); ok {
			connectionUIDs = append(connectionUIDs, connectionUID)
		}
	}
	generalDashUID := createdDashInGeneral.GetName()
	accessibleDashUID := createdDashInAccessible.GetName()
	inaccessibleDashUID := createdDashInInaccessible.GetName()
	require.Contains(t, connectionUIDs, generalDashUID, "Admin should see dashboard in general folder")
	require.Contains(t, connectionUIDs, accessibleDashUID, "Admin should see dashboard in accessible folder")
	require.Contains(t, connectionUIDs, inaccessibleDashUID, "Admin should see dashboard in inaccessible folder")

	limitedUser := ctx.Helper.createUser(t, "limited-user", org.RoleViewer, nil)
	// can access accessibleFolder but not inaccessibleFolder
	setResourceUserPermission(t, ctx, ctx.AdminUser, false, accessibleFolder.UID, addUserPermission(t, nil, limitedUser, ResourcePermissionLevelView))
	setResourceUserPermission(t, ctx, ctx.AdminUser, false, inaccessibleFolder.UID, []ResourcePermissionSetting{})
	connectionsDataLimited, err := getDashboardViaHTTP(t, &ctx, connectionsURL, limitedUser)
	require.NoError(t, err)
	require.NotNil(t, connectionsDataLimited)
	connectionsLimited := connectionsDataLimited["result"].([]interface{})
	require.Len(t, connectionsLimited, 2, "Limited user should only see connections to accessible dashboards")

	connectionUIDsLimited := make([]string, 0, len(connectionsLimited))
	for _, conn := range connectionsLimited {
		connMap := conn.(map[string]interface{})
		if connectionUID, ok := connMap["connectionUid"].(string); ok {
			connectionUIDsLimited = append(connectionUIDsLimited, connectionUID)
		}
	}
	require.Contains(t, connectionUIDsLimited, generalDashUID, "Limited user should see dashboard in general folder")
	require.Contains(t, connectionUIDsLimited, accessibleDashUID, "Limited user should see dashboard in accessible folder")
	require.NotContains(t, connectionUIDsLimited, inaccessibleDashUID, "Limited user should NOT see dashboard in inaccessible folder")

	err = adminClient.Delete(t.Context(), createdDashInGeneral.GetName(), v1.DeleteOptions{})
	require.NoError(t, err)
	err = adminClient.Delete(t.Context(), createdDashInAccessible.GetName(), v1.DeleteOptions{})
	require.NoError(t, err)
	err = adminClient.Delete(t.Context(), createdDashInInaccessible.GetName(), v1.DeleteOptions{})
	require.NoError(t, err)
}

// folderHierarchySetup holds the common test data for folder hierarchy tests.
type folderHierarchySetup struct {
	ctx              TestContext
	parentFolder     *folder.Folder
	childFolder      *folder.Folder
	grandchildFolder *folder.Folder
	libraryElements  []string
	testUser         apiserver.User
}

// setupFolderHierarchy creates a nested folder structure with library elements and a test user.
func setupFolderHierarchy(t *testing.T, helper *dashboardTestEnv) folderHierarchySetup {
	t.Helper()

	ctx := createTestContext(t, helper, helper.Org1)

	// Create a nested folder structure: parentFolder -> childFolder -> grandchildFolder
	parentFolder, err := createFolder(t, ctx.Helper, ctx.AdminUser, "ParentFolder")
	require.NoError(t, err)
	require.NotNil(t, parentFolder)

	childFolder, err := createSubFolder(t, ctx.Helper, ctx.AdminUser, "ChildFolder", parentFolder.UID)
	require.NoError(t, err)
	require.NotNil(t, childFolder)

	grandchildFolder, err := createSubFolder(t, ctx.Helper, ctx.AdminUser, "GrandchildFolder", childFolder.UID)
	require.NoError(t, err)
	require.NotNil(t, grandchildFolder)

	libraryElements := make([]string, 0, 3)
	for _, f := range []*folder.Folder{parentFolder, childFolder, grandchildFolder} {
		libraryElement, err := createLibraryElement(t, ctx, ctx.AdminUser, "Library Element in "+f.Title, f.UID)
		require.NoError(t, err)
		libraryElements = append(libraryElements, libraryElement)
	}

	testUser := ctx.Helper.createUser(t, "hierarchy-test-user", org.RoleViewer, nil)

	return folderHierarchySetup{
		ctx:              ctx,
		parentFolder:     parentFolder,
		childFolder:      childFolder,
		grandchildFolder: grandchildFolder,
		libraryElements:  libraryElements,
		testUser:         testUser,
	}
}

// getVisibleLibraryElementUIDs returns the UIDs and total count of library elements visible to the user.
func getVisibleLibraryElementUIDs(t *testing.T, ctx *TestContext, user apiserver.User) ([]string, int) {
	t.Helper()
	listData, err := getDashboardViaHTTP(t, ctx, "/api/library-elements", user)
	require.NoError(t, err)
	require.NotNil(t, listData)

	result := listData["result"].(map[string]interface{})
	elements := result["elements"].([]interface{})
	totalCount := int(result["totalCount"].(float64))

	visibleUIDs := make([]string, 0, len(elements))
	for _, elem := range elements {
		elemMap := elem.(map[string]interface{})
		if uid, ok := elemMap["uid"].(string); ok {
			visibleUIDs = append(visibleUIDs, uid)
		}
	}
	return visibleUIDs, totalCount
}

// TestIntegrationLibraryElementFolderHierarchy tests that permissions are correctly propagated in a folder hierarchy.
// Each sub-test uses its own K8sTestHelper to ensure independent folder tree caches.
func testIntegrationLibraryElementFolderHierarchy(t *testing.T, configure func(*setting.Cfg)) {
	testutil.SkipIntegrationTestInShortMode(t)

	opts := apiserver.Options{
		FeatureFlags: []string{
			featuremgmt.FlagLibraryelementsKubernetesLibraryPanels,
		},
		Configure: func(cfg *setting.Cfg) {
			configure(cfg)
			cfg.Raw.Section("authorization").Key("cache_ttl").SetValue("0")
		},
	}
	// Test 1: Parent folder access grants access to child folder library elements (inherited permissions)
	t.Run("parent access grants child access", func(t *testing.T) {
		helper := newDashboardTestEnv(t, opts)

		s := setupFolderHierarchy(t, helper)

		// Give user access to the parent folder
		setResourceUserPermission(t, s.ctx, s.ctx.AdminUser, false, s.parentFolder.UID, addUserPermission(t, nil, s.testUser, ResourcePermissionLevelView))

		visibleUIDs, totalCount := getVisibleLibraryElementUIDs(t, &s.ctx, s.testUser)

		// User with parent folder access should see ALL library elements
		require.Contains(t, visibleUIDs, s.libraryElements[0])
		require.Contains(t, visibleUIDs, s.libraryElements[1])
		require.Contains(t, visibleUIDs, s.libraryElements[2])
		require.Len(t, visibleUIDs, 3)
		require.Equal(t, 3, totalCount)
	})

	// Test 2: Child folder access does NOT grant access to parent folder library elements (no reverse inheritance)
	t.Run("child access does not grant parent access", func(t *testing.T) {
		helper := newDashboardTestEnv(t, opts)

		s := setupFolderHierarchy(t, helper)

		// Remove default viewer access to parent folder so only explicit permissions apply
		setResourceUserPermission(t, s.ctx, s.ctx.AdminUser, false, s.parentFolder.UID, []ResourcePermissionSetting{})

		// Give user access to ONLY the grandchild folder
		setResourceUserPermission(t, s.ctx, s.ctx.AdminUser, false, s.grandchildFolder.UID, addUserPermission(t, nil, s.testUser, ResourcePermissionLevelView))

		visibleUIDs, totalCount := getVisibleLibraryElementUIDs(t, &s.ctx, s.testUser)

		// User should ONLY see the library element in the grandchild folder
		require.Contains(t, visibleUIDs, s.libraryElements[2])
		require.NotContains(t, visibleUIDs, s.libraryElements[1])
		require.NotContains(t, visibleUIDs, s.libraryElements[0])
		require.Len(t, visibleUIDs, 1)
		require.Equal(t, 1, totalCount)
	})
}

// createSubFolder creates a folder with a parent folder
func createSubFolder(t *testing.T, helper *dashboardTestEnv, user apiserver.User, title string, parentUID string) (*folder.Folder, error) {
	t.Helper()

	folderClient := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
		User:      user,
		Namespace: apirequest.GetNamespaceMapper(helper.Cfg)(user.Identity.GetOrgID()),
		GVR:       getFolderGVR(),
	})

	folderObj := createFolderObject(t, title, apirequest.GetNamespaceMapper(helper.Cfg)(user.Identity.GetOrgID()), parentUID)

	createdFolder, err := folderClient.Create(t.Context(), folderObj, v1.CreateOptions{})
	if err != nil {
		return nil, err
	}

	helper.AwaitZanzanaReconcile(t, helper.Org1.Admin)

	meta, _ := utils.MetaAccessor(createdFolder)

	return &folder.Folder{
		UID:       createdFolder.GetName(),
		Title:     meta.FindTitle(""),
		ParentUID: parentUID,
	}, nil
}

const libraryPanelPathFormat = "/api/library-elements/%s"

func requireLibraryPanelRead(
	t *testing.T, helper *dashboardTestEnv, caller apiserver.User, uid string, wantStatus int,
) map[string]interface{} {
	t.Helper()

	response := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User:   caller,
		Method: http.MethodGet,
		Path:   fmt.Sprintf(libraryPanelPathFormat, uid),
	}, &map[string]interface{}{})
	require.Equal(t, wantStatus, response.Response.StatusCode, string(response.Body))
	if wantStatus != http.StatusOK {
		return nil
	}

	result, ok := (*response.Result)["result"].(map[string]interface{})
	require.True(t, ok, "response must contain a library panel")
	return result
}

func requireLibraryPanelWritesDenied(
	t *testing.T, helper *dashboardTestEnv, caller, admin apiserver.User, uid string,
) {
	t.Helper()

	before := requireLibraryPanelRead(t, helper, admin, uid, http.StatusOK)
	patch, err := json.Marshal(map[string]interface{}{
		"name":    "Unauthorized rename",
		"version": before["version"],
		"model":   before["model"],
	})
	require.NoError(t, err)

	requests := []struct {
		method string
		body   []byte
	}{
		{method: http.MethodPatch, body: patch},
		{method: http.MethodDelete},
	}

	for _, request := range requests {
		response := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
			User:   caller,
			Method: request.method,
			Path:   fmt.Sprintf(libraryPanelPathFormat, uid),
			Body:   request.body,
		}, &struct{}{})
		require.Equal(t, http.StatusForbidden, response.Response.StatusCode, string(response.Body))

		after := requireLibraryPanelRead(t, helper, admin, uid, http.StatusOK)
		require.Equal(t, before, after, "denied %s must not change the panel", request.method)
	}
}
