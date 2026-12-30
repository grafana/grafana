package dashboards

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	authlib "github.com/grafana/authlib/types"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	dashv2beta1 "github.com/grafana/grafana/apps/dashboard/pkg/apis/dashboard/v2beta1"
	iamv0 "github.com/grafana/grafana/apps/iam/pkg/apis/iam/v0alpha1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apiserver/rest"
	apirequest "github.com/grafana/grafana/pkg/services/apiserver/endpoints/request"
	"github.com/grafana/grafana/pkg/services/dashboards/dashboardpreferences"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationDashboardPreferencesUserCleanup(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	helper := newDashboardEnvironment(t, apiserver.Options{}).withSecondOrg(t)

	orgB := helper.OrgB.OrgID
	viewerUID := helper.Org1.Viewer.Identity.GetIdentifier()
	seedDashboardPreferencesUserTier(t, helper, 1, viewerUID)
	seedDashboardPreferencesUserTier(t, helper, orgB, viewerUID)

	t.Run("removing a user from an org deletes their preferences in that org only", func(t *testing.T) {
		u, id, uid := createDashboardPreferencesCleanupViewer(t, helper, "prefs-cleanup-org-removal")
		require.NoError(t, helper.Organizations.AddOrgUser(helper.Context(t.Context()), &org.AddOrgUserCommand{
			OrgID: orgB, UserID: u.Identity.UserID, Role: authlib.RoleViewer,
		}))
		seedDashboardPreferencesUserTier(t, helper, 1, uid)
		seedDashboardPreferencesUserTier(t, helper, orgB, uid)

		rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
			User:   helper.Org1.Admin,
			Method: http.MethodDelete,
			Path:   fmt.Sprintf("/api/orgs/%d/users/%d", orgB, id),
		}, &struct{}{})
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode, "body: %s", string(rsp.Body))

		requireDashboardPreferencesUserTier(t, helper, orgB, uid, false)
		requireDashboardPreferencesUserTier(t, helper, 1, uid, true)
		requireDashboardPreferencesUserTier(t, helper, orgB, viewerUID, true)
	})

	t.Run("deleting a user deletes their preferences in every org", func(t *testing.T) {
		u, id, uid := createDashboardPreferencesCleanupViewer(t, helper, "prefs-cleanup-user-delete")
		require.NoError(t, helper.Organizations.AddOrgUser(helper.Context(t.Context()), &org.AddOrgUserCommand{
			OrgID: orgB, UserID: u.Identity.UserID, Role: authlib.RoleViewer,
		}))
		seedDashboardPreferencesUserTier(t, helper, 1, uid)
		seedDashboardPreferencesUserTier(t, helper, orgB, uid)

		rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
			User:   helper.Org1.Admin,
			Method: http.MethodDelete,
			Path:   fmt.Sprintf("/api/admin/users/%d", id),
		}, &struct{}{})
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode, "body: %s", string(rsp.Body))

		requireDashboardPreferencesUserTier(t, helper, 1, uid, false)
		requireDashboardPreferencesUserTier(t, helper, orgB, uid, false)
		requireDashboardPreferencesUserTier(t, helper, 1, viewerUID, true)
		requireDashboardPreferencesUserTier(t, helper, orgB, viewerUID, true)
	})

	t.Run("removing a user from their only org deletes their preferences", func(t *testing.T) {
		_, id, uid := createDashboardPreferencesCleanupViewer(t, helper, "prefs-cleanup-orphan")
		seedDashboardPreferencesUserTier(t, helper, 1, uid)

		rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
			User:   helper.Org1.Admin,
			Method: http.MethodDelete,
			Path:   fmt.Sprintf("/api/org/users/%d", id),
		}, &struct {
			Message string `json:"message"`
		}{})
		require.Equal(t, http.StatusOK, rsp.Response.StatusCode, "body: %s", string(rsp.Body))
		require.Equal(t, "User deleted", rsp.Result.Message)

		requireDashboardPreferencesUserTier(t, helper, 1, uid, false)
	})
}

func TestIntegrationDashboardPreferencesUserCleanupKubernetesUsers(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	for _, mode := range []rest.DualWriterMode{rest.Mode0, rest.Mode5} {
		t.Run(fmt.Sprintf("dual writer mode %d", mode), func(t *testing.T) {
			t.Parallel()
			helper := newDashboardEnvironment(t, apiserver.Options{
				FeatureFlags: []string{
					featuremgmt.FlagGrafanaAPIServerWithExperimentalAPIs,
					featuremgmt.FlagKubernetesUsersApi,
					featuremgmt.FlagKubernetesUsersRedirect,
					featuremgmt.FlagGrafanaDashboardPreferences,
				},
				Configure: func(cfg *setting.Cfg) {
					cfg.RBAC.SingleOrganization = true
					cfg.Raw.Section("iam").Key("api").SetValue("users")
					cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
						"users.iam.grafana.app": {DualWriterMode: mode},
					}
				},
				Register: func(env *apiserver.Environment) { env.RegisterIAM(t) },
			})

			ctx := t.Context()
			users := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
				User:      helper.Org1.Admin,
				Namespace: apirequest.GetNamespaceMapper(helper.Cfg)(1),
				GVR:       iamv0.UserResourceInfo.GroupVersionResource(),
			})

			t.Run("a dry-run User delete keeps the user's preferences", func(t *testing.T) {
				_, uid := createDashboardPreferencesCleanupUser(t, helper, "prefs-cleanup-dry-run")
				seedDashboardPreferencesUserTier(t, helper, 1, uid)

				err := users.Delete(ctx, uid, metav1.DeleteOptions{DryRun: []string{metav1.DryRunAll}})
				require.NoError(t, err)

				requireDashboardPreferencesUserTier(t, helper, 1, uid, true)
			})

			t.Run("deleting the User object deletes the user's preferences", func(t *testing.T) {
				_, uid := createDashboardPreferencesCleanupUser(t, helper, "prefs-cleanup-user-api")
				seedDashboardPreferencesUserTier(t, helper, 1, uid)

				err := users.Delete(ctx, uid, metav1.DeleteOptions{})
				require.NoError(t, err)

				requireDashboardPreferencesUserTier(t, helper, 1, uid, false)
			})

			t.Run("deleting a user through the admin API deletes their preferences", func(t *testing.T) {
				id, uid := createDashboardPreferencesCleanupUser(t, helper, "prefs-cleanup-admin-api")
				seedDashboardPreferencesUserTier(t, helper, 1, uid)

				rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: http.MethodDelete,
					Path:   fmt.Sprintf("/api/admin/users/%d", id),
				}, &struct{}{})
				require.Equal(t, http.StatusOK, rsp.Response.StatusCode, "body: %s", string(rsp.Body))

				requireDashboardPreferencesUserTier(t, helper, 1, uid, false)
			})

			t.Run("other users' preferences are kept", func(t *testing.T) {
				_, uid := createDashboardPreferencesCleanupUser(t, helper, "prefs-cleanup-deleted")
				_, otherUID := createDashboardPreferencesCleanupUser(t, helper, "prefs-cleanup-kept")
				seedDashboardPreferencesUserTier(t, helper, 1, uid)
				seedDashboardPreferencesUserTier(t, helper, 1, otherUID)

				err := users.Delete(ctx, uid, metav1.DeleteOptions{})
				require.NoError(t, err)

				requireDashboardPreferencesUserTier(t, helper, 1, uid, false)
				requireDashboardPreferencesUserTier(t, helper, 1, otherUID, true)
			})

			t.Run("a missing tier is an object-level NotFound", func(t *testing.T) {
				name := dashv2beta1.DashboardPreferencesUserName(helper.Org1.Editor.Identity.GetIdentifier())

				err := helper.GetResourceClient(t, apiserver.ResourceClientArgs{User: helper.Org1.Editor, GVR: dashv2beta1.DashboardPreferencesResourceInfo.GroupVersionResource()}).Delete(ctx, name, metav1.DeleteOptions{})
				require.True(t, dashboardpreferences.IsNotFound(err, name), "expected the cleaner to read this as a missing object, got %v", err)
			})
		})
	}
}

// createDashboardPreferencesCleanupViewer creates a Viewer in org 1 and returns the user, its ID and its UID.
func createDashboardPreferencesCleanupViewer(t *testing.T, helper *dashboardEnvironment, name string) (apiserver.User, int64, string) {
	t.Helper()
	u := helper.CreateUser(t, &user.CreateUserCommand{
		Login: name, Password: "test-password", OrgID: helper.Org1.OrgID, DefaultOrgRole: string(org.RoleViewer),
	})
	id, err := identity.UserIdentifier(u.Identity.GetID())
	require.NoError(t, err)
	uid := u.Identity.GetIdentifier()
	require.NotEmpty(t, uid)
	return u, id, uid
}

// createDashboardPreferencesCleanupUser creates a user through the admin API and returns its ID and UID.
func createDashboardPreferencesCleanupUser(t *testing.T, helper *dashboardEnvironment, login string) (int64, string) {
	t.Helper()
	body, err := json.Marshal(map[string]string{
		"name":     login,
		"email":    login + "@example.com",
		"login":    login,
		"password": "password123",
	})
	require.NoError(t, err)

	rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User:   helper.Org1.Admin,
		Method: http.MethodPost,
		Path:   "/api/admin/users",
		Body:   body,
	}, &struct {
		ID  int64  `json:"id"`
		UID string `json:"uid"`
	}{})
	require.Equal(t, http.StatusOK, rsp.Response.StatusCode, "body: %s", string(rsp.Body))
	require.NotZero(t, rsp.Result.ID)
	require.NotEmpty(t, rsp.Result.UID)
	return rsp.Result.ID, rsp.Result.UID
}

// seedDashboardPreferencesUserTier writes user-<userUID> straight into unified storage, so that it
// also works while the API refuses writes because grafana.dashboardPreferences is off.
func seedDashboardPreferencesUserTier(t *testing.T, helper *dashboardEnvironment, orgID int64, userUID string) {
	t.Helper()
	ctx, _ := identity.WithServiceIdentity(helper.Context(t.Context()), orgID)
	key := dashboardPreferencesUserTierKey(helper, orgID, userUID)
	value, err := json.Marshal(map[string]any{
		"apiVersion": dashv2beta1.DashboardPreferencesResourceInfo.GroupVersion().String(),
		"kind":       dashv2beta1.DashboardPreferencesResourceInfo.GroupVersionKind().Kind,
		"metadata": map[string]any{
			"name":      key.Name,
			"namespace": key.Namespace,
		},
		"spec": preloadDashboardPreferencesSpec(),
	})
	require.NoError(t, err)
	_, err = helper.ResourceClient.Create(ctx, &resourcepb.CreateRequest{Key: key, Value: value})
	require.NoError(t, err)
}

// requireDashboardPreferencesUserTier checks whether user-<userUID> is in unified storage.
func requireDashboardPreferencesUserTier(t *testing.T, helper *dashboardEnvironment, orgID int64, userUID string, wantPresent bool) {
	t.Helper()
	serviceCtx, _ := identity.WithServiceIdentity(helper.Context(t.Context()), orgID)
	rsp, err := helper.ResourceClient.Read(serviceCtx, &resourcepb.ReadRequest{Key: dashboardPreferencesUserTierKey(helper, orgID, userUID)})
	if wantPresent {
		require.NoError(t, err)
		require.NotEmpty(t, rsp.GetValue())
		return
	}
	require.Error(t, err)
	res := resource.AsErrorResult(err)
	require.NotNil(t, res)
	require.Equal(t, int32(http.StatusNotFound), res.Code)
}

func dashboardPreferencesUserTierKey(helper *dashboardEnvironment, orgID int64, userUID string) *resourcepb.ResourceKey {
	gr := dashv2beta1.DashboardPreferencesResourceInfo.GroupResource()
	return &resourcepb.ResourceKey{
		Namespace: apirequest.GetNamespaceMapper(helper.Cfg)(orgID),
		Group:     gr.Group,
		Resource:  gr.Resource,
		Name:      dashv2beta1.DashboardPreferencesUserName(userUID),
	}
}
