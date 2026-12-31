package user

import (
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/licensing/licensingtest"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

// cleanupUser deletes a test user. A failure is logged rather than asserted.
func cleanupUser(t *testing.T, helper *testEnvironment, userID int64) {
	t.Helper()
	rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
		User:   helper.Org1.Admin,
		Method: "DELETE",
		Path:   fmt.Sprintf("/api/admin/users/%d", userID),
	}, &struct{}{})
	if rsp.Response == nil || rsp.Response.StatusCode != 200 {
		status, body := 0, ""
		if rsp.Response != nil {
			status, body = rsp.Response.StatusCode, string(rsp.Body)
		}
		t.Logf("cleanup: deleting user %d returned status %d, body: %s", userID, status, body)
	}
}

// go test --tags "pro" -timeout 120s -run ^TestIntegrationUserServiceGet$ github.com/grafana/grafana/pkg/tests/apis/iam -count=1
func TestIntegrationUserServiceGet(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	type createUserResponse struct {
		ID  int64  `json:"id"`
		UID string `json:"uid"`
	}

	type lookupResponse struct {
		UID   string `json:"uid"`
		Name  string `json:"name"`
		Email string `json:"email"`
		Login string `json:"login"`
	}

	for _, mode := range []rest.DualWriterMode{rest.Mode0, rest.Mode1, rest.Mode2, rest.Mode3, rest.Mode4, rest.Mode5} {
		t.Run(fmt.Sprintf("dual writer mode %d", mode), func(t *testing.T) {
			t.Parallel()
			helper := newTestEnvironment(t, apiserver.Options{
				Configure: func(cfg *setting.Cfg) {
					cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
						"users.iam.grafana.app": {
							DualWriterMode: mode,
						},
					}
				},
				FeatureFlags: []string{
					featuremgmt.FlagGrafanaAPIServerWithExperimentalAPIs,
					featuremgmt.FlagKubernetesUsersApi,
					featuremgmt.FlagKubernetesUsersRedirect,
				},
			})

			firstUser := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
				User:   helper.Org1.Admin,
				Method: "POST",
				Path:   "/api/admin/users",
				Body:   []byte(`{"name": "First User", "email": "first@example.com", "login": "first-user", "password": "password123"}`),
			}, &createUserResponse{})

			require.NotNil(t, firstUser)
			require.Equal(t, 200, firstUser.Response.StatusCode, "body: %s", string(firstUser.Body))
			require.NotEmpty(t, firstUser.Result.UID)

			secondUser := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
				User:   helper.Org1.Admin,
				Method: "POST",
				Path:   "/api/admin/users",
				Body:   []byte(`{"name": "Second User", "email": "second@example.com", "login": "second-user", "password": "password123"}`),
			}, &createUserResponse{})

			require.NotNil(t, secondUser)
			require.Equal(t, 200, secondUser.Response.StatusCode, "body: %s", string(secondUser.Body))
			require.NotEmpty(t, secondUser.Result.UID)

			t.Cleanup(func() {
				cleanupUser(t, helper, firstUser.Result.ID)
				cleanupUser(t, helper, secondUser.Result.ID)
			})

			// /api/users/lookup routes through UserK8sService.GetByLogin
			t.Run("should find user by email via GetByLogin", func(t *testing.T) {
				byEmailRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "GET",
					Path:   "/api/users/lookup?loginOrEmail=first@example.com",
				}, &lookupResponse{})

				require.Equal(t, 200, byEmailRsp.Response.StatusCode, "body: %s", string(byEmailRsp.Body))
				require.Equal(t, firstUser.Result.UID, byEmailRsp.Result.UID)
				require.Equal(t, "First User", byEmailRsp.Result.Name)
				require.Equal(t, "first@example.com", byEmailRsp.Result.Email)
				require.Equal(t, "first-user", byEmailRsp.Result.Login)
			})

			// /api/users/lookup routes through UserK8sService.GetByLogin
			t.Run("should find user by login via GetByLogin", func(t *testing.T) {
				byLoginRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "GET",
					Path:   "/api/users/lookup?loginOrEmail=second-user",
				}, &lookupResponse{})

				require.Equal(t, 200, byLoginRsp.Response.StatusCode, "body: %s", string(byLoginRsp.Body))
				require.Equal(t, secondUser.Result.UID, byLoginRsp.Result.UID)
				require.Equal(t, "Second User", byLoginRsp.Result.Name)
				require.Equal(t, "second@example.com", byLoginRsp.Result.Email)
				require.Equal(t, "second-user", byLoginRsp.Result.Login)
			})

			t.Run("should return 404 for unknown login", func(t *testing.T) {
				notFoundRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "GET",
					Path:   "/api/users/lookup?loginOrEmail=nobody",
				}, &lookupResponse{})

				require.Equal(t, 404, notFoundRsp.Response.StatusCode)
			})
		})
	}
}

// go test --tags "pro" -timeout 120s -run ^TestIntegrationUserServiceUpdate$ github.com/grafana/grafana/pkg/tests/apis/iam -count=1
func TestIntegrationUserServiceUpdate(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	type createUserResponse struct {
		ID  int64  `json:"id"`
		UID string `json:"uid"`
	}

	for _, mode := range []rest.DualWriterMode{rest.Mode0, rest.Mode1, rest.Mode2, rest.Mode3, rest.Mode4, rest.Mode5} {
		t.Run(fmt.Sprintf("dual writer mode %d", mode), func(t *testing.T) {
			t.Parallel()
			helper := newTestEnvironment(t, apiserver.Options{
				Configure: func(cfg *setting.Cfg) {
					cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
						"users.iam.grafana.app": {
							DualWriterMode: mode,
						},
					}
				},
				FeatureFlags: []string{
					featuremgmt.FlagGrafanaAPIServerWithExperimentalAPIs,
					featuremgmt.FlagKubernetesUsersApi,
					featuremgmt.FlagKubernetesUsersRedirect,
				},
			})

			createRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
				User:   helper.Org1.Admin,
				Method: "POST",
				Path:   "/api/admin/users",
				Body:   []byte(`{"name": "Original Name", "email": "update-test-user@example.com", "login": "update-test-user", "password": "password123"}`),
			}, &createUserResponse{})

			require.NotNil(t, createRsp)
			require.Equal(t, 200, createRsp.Response.StatusCode, "body: %s", string(createRsp.Body))
			require.NotEmpty(t, createRsp.Result.UID)

			t.Run("should update user via k8s service and verify it using /api/users/:id", func(t *testing.T) {
				require.NotZero(t, createRsp.Result.ID)

				t.Cleanup(func() {
					cleanupUser(t, helper, createRsp.Result.ID)
				})

				updateRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "PUT",
					Path:   fmt.Sprintf("/api/users/%d", createRsp.Result.ID),
					Body:   []byte(`{"name": "Updated Name", "email": "updated@example.com", "login": "updated-user"}`),
				}, &struct{}{})
				require.Equal(t, 200, updateRsp.Response.StatusCode, "body: %s", string(updateRsp.Body))

				type getUserResponse struct {
					ID    int64  `json:"id"`
					Name  string `json:"name"`
					Email string `json:"email"`
					Login string `json:"login"`
				}

				getRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "GET",
					Path:   fmt.Sprintf("/api/users/%d", createRsp.Result.ID),
				}, &getUserResponse{})

				require.Equal(t, 200, getRsp.Response.StatusCode, "body: %s", string(getRsp.Body))
				require.Equal(t, "Updated Name", getRsp.Result.Name)
				require.Equal(t, "updated@example.com", getRsp.Result.Email)
				require.Equal(t, "updated-user", getRsp.Result.Login)
			})
		})
	}
}

// go test --tags "pro" -timeout 120s -run ^TestIntegrationUserService$ github.com/grafana/grafana/pkg/tests/apis/iam -count=1
func TestIntegrationUserService(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	type createUserResponse struct {
		ID  int64  `json:"id"`
		UID string `json:"uid"`
	}

	for _, mode := range []rest.DualWriterMode{rest.Mode0, rest.Mode1, rest.Mode2, rest.Mode3, rest.Mode4, rest.Mode5} {
		t.Run(fmt.Sprintf("dual writer mode %d", mode), func(t *testing.T) {
			t.Parallel()
			helper := newTestEnvironment(t, apiserver.Options{
				Configure: func(cfg *setting.Cfg) {
					cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
						"users.iam.grafana.app": {
							DualWriterMode: mode,
						},
					}
				},
				FeatureFlags: []string{
					featuremgmt.FlagGrafanaAPIServerWithExperimentalAPIs,
					featuremgmt.FlagKubernetesUsersApi,
					featuremgmt.FlagKubernetesUsersRedirect,
				},
			})

			createRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
				User:   helper.Org1.Admin,
				Method: "POST",
				Path:   "/api/admin/users",
				Body:   []byte(`{"name": "K8s Service User", "email": "k8s-service-user@example.com", "login": "k8s-service-user", "password": "password123"}`),
			}, &createUserResponse{})

			require.NotNil(t, createRsp)
			require.Equal(t, 200, createRsp.Response.StatusCode, "body: %s", string(createRsp.Body))
			require.NotEmpty(t, createRsp.Result.UID)

			t.Run("should create user via k8s service and verify it using /api/users/:id", func(t *testing.T) {
				require.NotZero(t, createRsp.Result.ID)

				t.Cleanup(func() {
					cleanupUser(t, helper, createRsp.Result.ID)
				})

				type getUserResponse struct {
					ID    int64  `json:"id"`
					UID   string `json:"uid"`
					Name  string `json:"name"`
					Email string `json:"email"`
					Login string `json:"login"`
				}

				getRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "GET",
					Path:   fmt.Sprintf("/api/users/%d", createRsp.Result.ID),
				}, &getUserResponse{})

				require.Equal(t, 200, getRsp.Response.StatusCode, "body: %s", string(getRsp.Body))
				require.Equal(t, createRsp.Result.ID, getRsp.Result.ID)
				require.Equal(t, createRsp.Result.UID, getRsp.Result.UID)
				require.Equal(t, "K8s Service User", getRsp.Result.Name)
				require.Equal(t, "k8s-service-user@example.com", getRsp.Result.Email)
				require.Equal(t, "k8s-service-user", getRsp.Result.Login)
			})
		})
	}
}

// go test --tags "pro" -timeout 120s -run ^TestIntegrationUserServiceDelete$ github.com/grafana/grafana/pkg/tests/apis/iam -count=1
func TestIntegrationUserServiceDelete(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	type createUserResponse struct {
		ID  int64  `json:"id"`
		UID string `json:"uid"`
	}

	type getUserResponse struct {
		ID    int64  `json:"id"`
		UID   string `json:"uid"`
		Name  string `json:"name"`
		Email string `json:"email"`
		Login string `json:"login"`
	}

	for _, mode := range []rest.DualWriterMode{rest.Mode0, rest.Mode1, rest.Mode2, rest.Mode3, rest.Mode4, rest.Mode5} {
		t.Run(fmt.Sprintf("dual writer mode %d", mode), func(t *testing.T) {
			t.Parallel()
			helper := newTestEnvironment(t, apiserver.Options{
				Configure: func(cfg *setting.Cfg) {
					cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
						"users.iam.grafana.app": {
							DualWriterMode: mode,
						},
					}
				},
				FeatureFlags: []string{
					featuremgmt.FlagGrafanaAPIServerWithExperimentalAPIs,
					featuremgmt.FlagKubernetesUsersApi,
					featuremgmt.FlagKubernetesUsersRedirect,
				},
			})

			createRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
				User:   helper.Org1.Admin,
				Method: "POST",
				Path:   "/api/admin/users",
				Body:   []byte(`{"name": "Delete Test User", "email": "delete-test@example.com", "login": "delete-test-user", "password": "password123"}`),
			}, &createUserResponse{})
			require.Equal(t, 200, createRsp.Response.StatusCode, "body: %s", string(createRsp.Body))
			require.NotZero(t, createRsp.Result.ID)
			require.NotEmpty(t, createRsp.Result.UID)

			t.Run("user exists after creation", func(t *testing.T) {
				getRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "GET",
					Path:   fmt.Sprintf("/api/users/%d", createRsp.Result.ID),
				}, &getUserResponse{})
				require.Equal(t, 200, getRsp.Response.StatusCode, "body: %s", string(getRsp.Body))
				require.Equal(t, createRsp.Result.ID, getRsp.Result.ID)
				require.Equal(t, createRsp.Result.UID, getRsp.Result.UID)
			})

			t.Run("delete succeeds", func(t *testing.T) {
				deleteRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "DELETE",
					Path:   fmt.Sprintf("/api/admin/users/%d", createRsp.Result.ID),
				}, &struct{}{})
				require.Equal(t, 200, deleteRsp.Response.StatusCode, "body: %s", string(deleteRsp.Body))
			})

			t.Run("user is gone after deletion", func(t *testing.T) {
				getRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "GET",
					Path:   fmt.Sprintf("/api/users/%d", createRsp.Result.ID),
				}, &getUserResponse{})
				require.Equal(t, 404, getRsp.Response.StatusCode, "body: %s", string(getRsp.Body))
			})
		})
	}
}

// go test --tags "pro" -timeout 120s -run ^TestIntegrationUserServiceSearch$ github.com/grafana/grafana/pkg/tests/apis/iam -count=1
func TestIntegrationUserServiceSearch(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	type createUserResponse struct {
		ID  int64  `json:"id"`
		UID string `json:"uid"`
	}

	type searchUserHit struct {
		ID         int64     `json:"id"`
		UID        string    `json:"uid"`
		Name       string    `json:"name"`
		Login      string    `json:"login"`
		Email      string    `json:"email"`
		Created    time.Time `json:"created"`
		AuthLabels []string  `json:"authLabels"`
	}

	type searchUsersResponse struct {
		TotalCount int64           `json:"totalCount"`
		Users      []searchUserHit `json:"users"`
		Page       int             `json:"page"`
		PerPage    int             `json:"perPage"`
	}

	for _, mode := range []rest.DualWriterMode{rest.Mode0, rest.Mode1, rest.Mode2, rest.Mode3, rest.Mode4, rest.Mode5} {
		t.Run(fmt.Sprintf("dual writer mode %d", mode), func(t *testing.T) {
			t.Parallel()
			helper := newTestEnvironment(t, apiserver.Options{
				Configure: func(cfg *setting.Cfg) {
					cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
						"users.iam.grafana.app": {
							DualWriterMode: mode,
						},
					}
				},
				FeatureFlags: []string{
					featuremgmt.FlagGrafanaAPIServerWithExperimentalAPIs,
					featuremgmt.FlagKubernetesUsersApi,
					featuremgmt.FlagKubernetesUsersRedirect,
				},
			})

			alphaUser := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
				User:   helper.Org1.Admin,
				Method: "POST",
				Path:   "/api/admin/users",
				Body:   []byte(`{"name": "Alpha User", "email": "alpha@example.com", "login": "alpha-user", "password": "password123"}`),
			}, &createUserResponse{})
			require.Equal(t, 200, alphaUser.Response.StatusCode, "body: %s", string(alphaUser.Body))
			require.NotEmpty(t, alphaUser.Result.UID)
			require.NotZero(t, alphaUser.Result.ID)

			betaUser := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
				User:   helper.Org1.Admin,
				Method: "POST",
				Path:   "/api/admin/users",
				Body:   []byte(`{"name": "Beta User", "email": "beta@example.com", "login": "beta-user", "password": "password123"}`),
			}, &createUserResponse{})
			require.Equal(t, 200, betaUser.Response.StatusCode, "body: %s", string(betaUser.Body))
			require.NotEmpty(t, betaUser.Result.UID)
			require.NotZero(t, betaUser.Result.ID)

			// Give alpha-user an external auth module so the search response carries its provider labels.
			userClient := helper.GetResourceClient(t, apiserver.ResourceClientArgs{
				User:      helper.Org1.Admin,
				Namespace: helper.Org1.Admin.Identity.Namespace,
				GVR:       gvrUsers,
			})
			ctx := t.Context()
			alphaObj, err := userClient.Get(ctx, alphaUser.Result.UID, metav1.GetOptions{})
			require.NoError(t, err)
			alphaSpec := alphaObj.Object["spec"].(map[string]interface{})
			alphaSpec["externalAuthInfo"] = []interface{}{
				map[string]interface{}{"module": "ldap", "authID": "alpha-ldap"},
			}
			alphaObj.Object["spec"] = alphaSpec
			_, err = userClient.Update(ctx, alphaObj, metav1.UpdateOptions{})
			require.NoError(t, err)

			require.Eventually(t, func() bool {
				rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User: helper.Org1.Admin, Method: "GET", Path: "/api/users/search?query=alpha",
				}, &searchUsersResponse{})
				return rsp.Result != nil && len(rsp.Result.Users) == 1 &&
					(mode < rest.Mode4 || slices.Contains(rsp.Result.Users[0].AuthLabels, "LDAP"))
			}, 10*time.Second, 10*time.Millisecond, "created user and auth labels should be searchable")

			t.Cleanup(func() {
				cleanupUser(t, helper, alphaUser.Result.ID)
				cleanupUser(t, helper, betaUser.Result.ID)
			})

			t.Run("should return users with correct fields", func(t *testing.T) {
				rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "GET",
					Path:   "/api/users/search?query=alpha",
				}, &searchUsersResponse{})
				require.Equal(t, 200, rsp.Response.StatusCode, "body: %s", string(rsp.Body))
				require.NotEmpty(t, rsp.Result.Users)

				var hit *searchUserHit
				for i := range rsp.Result.Users {
					if rsp.Result.Users[i].Login == "alpha-user" {
						hit = &rsp.Result.Users[i]
						break
					}
				}
				require.NotNil(t, hit, "alpha-user not found in search results")
				require.Equal(t, alphaUser.Result.UID, hit.UID)
				require.Equal(t, "Alpha User", hit.Name)
				require.Equal(t, "alpha@example.com", hit.Email)
				require.Equal(t, alphaUser.Result.ID, hit.ID)
				require.False(t, hit.Created.IsZero(), "created timestamp should be populated")
				if mode >= rest.Mode4 {
					require.Equal(t, []string{"LDAP"}, hit.AuthLabels, "external auth module should map to an auth label")
				} else {
					require.Empty(t, hit.AuthLabels, "legacy SQL search does not surface external auth modules")
				}
			})

			t.Run("should filter results by query", func(t *testing.T) {
				rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "GET",
					Path:   "/api/users/search?query=beta",
				}, &searchUsersResponse{})
				require.Equal(t, 200, rsp.Response.StatusCode, "body: %s", string(rsp.Body))

				foundBeta := false
				for _, u := range rsp.Result.Users {
					require.NotEqual(t, "alpha-user", u.Login, "alpha-user should not appear in beta search")
					if u.Login == "beta-user" {
						foundBeta = true
					}
				}
				require.True(t, foundBeta, "beta-user should be in search results")
			})

			t.Run("should return all users when no query given", func(t *testing.T) {
				rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "GET",
					Path:   "/api/users/search",
				}, &searchUsersResponse{})
				require.Equal(t, 200, rsp.Response.StatusCode, "body: %s", string(rsp.Body))
				require.GreaterOrEqual(t, rsp.Result.TotalCount, int64(2))

				logins := make([]string, 0, len(rsp.Result.Users))
				for _, u := range rsp.Result.Users {
					logins = append(logins, u.Login)
				}
				require.Contains(t, logins, "alpha-user")
				require.Contains(t, logins, "beta-user")
			})

			t.Run("should respect perpage and page parameters", func(t *testing.T) {
				rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "GET",
					Path:   "/api/users/search?perpage=1&page=1",
				}, &searchUsersResponse{})
				require.Equal(t, 200, rsp.Response.StatusCode, "body: %s", string(rsp.Body))
				require.Len(t, rsp.Result.Users, 1)
				require.Equal(t, 1, rsp.Result.Page)
				require.Equal(t, 1, rsp.Result.PerPage)
				require.GreaterOrEqual(t, rsp.Result.TotalCount, int64(2))

				allLogins := []string{rsp.Result.Users[0].Login}
				for page := 2; page <= int(rsp.Result.TotalCount); page++ {
					pageRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
						User:   helper.Org1.Admin,
						Method: "GET",
						Path:   fmt.Sprintf("/api/users/search?perpage=1&page=%d", page),
					}, &searchUsersResponse{})
					require.Equal(t, 200, pageRsp.Response.StatusCode, "body: %s", string(pageRsp.Body))
					if len(pageRsp.Result.Users) == 0 {
						break
					}
					allLogins = append(allLogins, pageRsp.Result.Users[0].Login)
				}
				require.Contains(t, allLogins, "alpha-user")
				require.Contains(t, allLogins, "beta-user")
			})

			for _, tc := range []struct {
				sortParam  string
				alphaFirst bool
			}{
				{"login-asc", true},
				{"login-desc", false},
				{"name-asc", true},
				{"name-desc", false},
				{"email-asc", true},
				{"email-desc", false},
			} {
				t.Run(fmt.Sprintf("should sort users by %s", tc.sortParam), func(t *testing.T) {
					rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
						User:   helper.Org1.Admin,
						Method: "GET",
						Path:   fmt.Sprintf("/api/users/search?sort=%s", tc.sortParam),
					}, &searchUsersResponse{})
					require.Equal(t, 200, rsp.Response.StatusCode, "body: %s", string(rsp.Body))

					alphaIdx, betaIdx := -1, -1
					for i, u := range rsp.Result.Users {
						switch u.Login {
						case "alpha-user":
							alphaIdx = i
						case "beta-user":
							betaIdx = i
						}
					}
					require.NotEqual(t, -1, alphaIdx, "alpha-user not found in results")
					require.NotEqual(t, -1, betaIdx, "beta-user not found in results")
					if tc.alphaFirst {
						require.Less(t, alphaIdx, betaIdx, "alpha-user should come before beta-user")
					} else {
						require.Greater(t, alphaIdx, betaIdx, "beta-user should come before alpha-user")
					}
				})
			}
		})
	}
}

// go test --tags "pro" -timeout 120s -run ^TestIntegrationUserServiceOrgUsers$ github.com/grafana/grafana/pkg/tests/apis/iam -count=1
func TestIntegrationUserServiceOrgUsers(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	type createUserResponse struct {
		ID  int64  `json:"id"`
		UID string `json:"uid"`
	}

	type orgUser struct {
		UserID int64  `json:"userId"`
		UID    string `json:"uid"`
		Login  string `json:"login"`
		Email  string `json:"email"`
		Role   string `json:"role"`
	}

	type searchOrgUsersResponse struct {
		OrgUsers   []orgUser `json:"orgUsers"`
		TotalCount int64     `json:"totalCount"`
	}

	logins := func(users []orgUser) []string {
		out := make([]string, 0, len(users))
		for _, u := range users {
			out = append(out, u.Login)
		}
		return out
	}

	for _, mode := range []rest.DualWriterMode{rest.Mode0, rest.Mode1, rest.Mode5} {
		t.Run(fmt.Sprintf("dual writer mode %d", mode), func(t *testing.T) {
			t.Parallel()
			helper := newTestEnvironment(t, apiserver.Options{
				Configure: func(cfg *setting.Cfg) {
					cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
						"users.iam.grafana.app": {
							DualWriterMode: mode,
						},
					}
				},
				FeatureFlags: []string{
					featuremgmt.FlagGrafanaAPIServerWithExperimentalAPIs,
					featuremgmt.FlagKubernetesUsersApi,
					featuremgmt.FlagKubernetesUsersRedirect,
				},
			})

			firstUser := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
				User:   helper.Org1.Admin,
				Method: "POST",
				Path:   "/api/admin/users",
				Body:   []byte(`{"name": "Org User One", "email": "org-user-one@example.com", "login": "org-user-one", "password": "password123"}`),
			}, &createUserResponse{})
			require.Equal(t, 200, firstUser.Response.StatusCode, "body: %s", string(firstUser.Body))
			require.NotEmpty(t, firstUser.Result.UID)

			secondUser := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
				User:   helper.Org1.Admin,
				Method: "POST",
				Path:   "/api/admin/users",
				Body:   []byte(`{"name": "Org User Two", "email": "org-user-two@example.com", "login": "org-user-two", "password": "password123"}`),
			}, &createUserResponse{})
			require.Equal(t, 200, secondUser.Response.StatusCode, "body: %s", string(secondUser.Body))
			require.NotEmpty(t, secondUser.Result.UID)

			t.Cleanup(func() {
				cleanupUser(t, helper, firstUser.Result.ID)
				cleanupUser(t, helper, secondUser.Result.ID)
			})

			t.Run("GET /api/org/users returns the org users via the redirect", func(t *testing.T) {
				rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "GET",
					Path:   "/api/org/users",
				}, &[]orgUser{})
				require.Equal(t, 200, rsp.Response.StatusCode, "body: %s", string(rsp.Body))

				got := logins(*rsp.Result)
				require.Contains(t, got, "org-user-one", "got: %v", got)
				require.Contains(t, got, "org-user-two", "got: %v", got)
			})

			// The non-paged list must return the same users as the paged variant;
			// they previously diverged because only the paged handler was redirected.
			t.Run("GET /api/org/users agrees with /api/org/users/search", func(t *testing.T) {
				listRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "GET",
					Path:   "/api/org/users",
				}, &[]orgUser{})
				require.Equal(t, 200, listRsp.Response.StatusCode, "body: %s", string(listRsp.Body))

				searchRsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "GET",
					Path:   "/api/org/users/search?perpage=100",
				}, &searchOrgUsersResponse{})
				require.Equal(t, 200, searchRsp.Response.StatusCode, "body: %s", string(searchRsp.Body))

				require.ElementsMatch(t, logins(searchRsp.Result.OrgUsers), logins(*listRsp.Result))
			})
			t.Run("GET /api/org/users/lookup respects directory visibility", func(t *testing.T) {
				scopeAttr, scopeID := "id", strconv.FormatInt(firstUser.Result.ID, 10)
				if mode >= rest.Mode4 {
					// Unified-only users have no legacy SQL row for the ID-to-UID resolver.
					scopeAttr, scopeID = "uid", firstUser.Result.UID
				}
				scoped := createUser(t, helper, "lookup-scoped", org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
					{Actions: []string{accesscontrol.ActionOrgUsersRead}, Resource: "users", ResourceAttribute: scopeAttr, ResourceID: scopeID},
				})
				teamPermissionsOnly := createUser(t, helper, "lookup-team-permissions", org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
					{Actions: []string{accesscontrol.ActionTeamsPermissionsWrite}, Resource: "teams", ResourceAttribute: "id", ResourceID: "*"},
				})
				hs := helper.HTTPServer
				cfg := helper.Cfg
				// Route authorization is registered with the startup license; swapping it below only changes the handler.
				routeEnforcement := hs.License.FeatureEnabled("accesscontrol.enforcement")
				for _, tt := range []struct {
					name    string
					enforce bool
					hidden  bool
					caller  apiserver.User
					want    []string
				}{
					{name: "team permission writers respect route enforcement", caller: teamPermissionsOnly, want: []string{"org-user-one", "org-user-two"}},
					{name: "team permission writers cannot see hidden users", hidden: true, caller: teamPermissionsOnly, want: []string{"org-user-one"}},
					{name: "without enforcement scoped callers see the directory", caller: scoped, want: []string{"org-user-one", "org-user-two"}},
					{name: "handler enforcement limits callers to their allowed users", enforce: true, caller: scoped, want: []string{"org-user-one"}},
					{name: "hidden users stay hidden without enforcement", hidden: true, caller: scoped, want: []string{"org-user-one"}},
					{name: "server admins can see hidden users", hidden: true, caller: helper.Org1.Admin, want: []string{"org-user-one", "org-user-two"}},
				} {
					t.Run(tt.name, func(t *testing.T) {
						oldLicense, oldHidden := hs.License, cfg.HiddenUsers
						t.Cleanup(func() { hs.License, cfg.HiddenUsers = oldLicense, oldHidden })
						license := licensingtest.NewFakeLicensing()
						license.On("FeatureEnabled", "accesscontrol.enforcement").Return(tt.enforce)
						hs.License = license
						if tt.hidden {
							cfg.HiddenUsers = map[string]struct{}{"org-user-two": {}}
						}
						require.EventuallyWithT(t, func(collect *assert.CollectT) {
							wantForbidden := routeEnforcement && tt.caller.Identity.GetUID() == teamPermissionsOnly.Identity.GetUID()
							var users *[]orgUser
							if !wantForbidden {
								users = &[]orgUser{}
							}
							rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
								User: tt.caller, Method: "GET", Path: "/api/org/users/lookup?query=org-user-",
							}, users)
							if wantForbidden {
								assert.Equal(collect, 403, rsp.Response.StatusCode, "body: %s", rsp.Body)
								return
							}
							assert.Equal(collect, 200, rsp.Response.StatusCode, "body: %s", rsp.Body)
							assert.ElementsMatch(collect, tt.want, logins(*rsp.Result))
						}, 10*time.Second, 100*time.Millisecond)
					})
				}
			})
		})
	}
}

// go test --tags "pro" -timeout 120s -run ^TestIntegrationUserServiceSearchAuthorization$ github.com/grafana/grafana/pkg/tests/apis/iam -count=1
func TestIntegrationUserServiceSearchAuthorization(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	type searchUserHit struct {
		UID   string `json:"uid"`
		Login string `json:"login"`
	}

	type searchUsersResponse struct {
		TotalCount int64           `json:"totalCount"`
		Users      []searchUserHit `json:"users"`
	}

	type createUserResponse struct {
		ID  int64  `json:"id"`
		UID string `json:"uid"`
	}

	for _, mode := range []rest.DualWriterMode{rest.Mode0, rest.Mode1, rest.Mode5} {
		t.Run(fmt.Sprintf("dual writer mode %d", mode), func(t *testing.T) {
			t.Parallel()
			helper := newTestEnvironment(t, apiserver.Options{
				Configure: func(cfg *setting.Cfg) {
					cfg.UnifiedStorage = map[string]setting.UnifiedStorageConfig{
						"users.iam.grafana.app": {DualWriterMode: mode},
					}
				},
				FeatureFlags: []string{
					featuremgmt.FlagGrafanaAPIServerWithExperimentalAPIs,
					featuremgmt.FlagKubernetesUsersApi,
					featuremgmt.FlagKubernetesUsersRedirect,
				},
			})

			alphaResp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
				User:   helper.Org1.Admin,
				Method: "POST",
				Path:   "/api/admin/users",
				Body:   []byte(`{"name": "alpha-authz", "email": "alpha-authz@example.com", "login": "alpha-authz", "password": "password123"}`),
			}, &createUserResponse{})
			require.Equal(t, 200, alphaResp.Response.StatusCode, "body: %s", string(alphaResp.Body))
			require.NotZero(t, alphaResp.Result.ID, "alpha create returned zero ID; body=%s", string(alphaResp.Body))
			alphaID := alphaResp.Result.ID

			betaResp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
				User:   helper.Org1.Admin,
				Method: "POST",
				Path:   "/api/admin/users",
				Body:   []byte(`{"name": "beta-authz", "email": "beta-authz@example.com", "login": "beta-authz", "password": "password123"}`),
			}, &createUserResponse{})
			require.Equal(t, 200, betaResp.Response.StatusCode, "body: %s", string(betaResp.Body))

			// The scoped user needs two grants to exercise the redirect + filter chain
			// end-to-end:
			//   1) users:read — required by the /api/users/search route gate (see the
			//      editor_route_gate sub-test above). Any scope is fine here; the
			//      gate only checks the action.
			//   2) org.users:read scoped to a single user — the data filter consults
			//      this. The scope format depends on which filter serves the
			//      response:
			//        Mode 0-3 (legacy SQL filter): accesscontrol.Filter at
			//          pkg/services/org/orgimpl/store.go:555 expects "users:id:" and
			//          builds `org_user.user_id IN (alphaID)`.
			//        Mode 4-5 (bleve via authzLimitedClient -> RBAC): the iam/users
			//          mapper uses attribute "uid", and the scope resolver translates
			//          stored "users:id:<N>" by reading the legacy SQL `user` table.
			//          In unified-only modes alpha isn't in legacy SQL, so we store
			//          the scope already in "users:uid:<UID>" form to bypass the
			//          resolver.
			orgUsersReadScopeAttr := "id"
			orgUsersReadScopeID := strconv.FormatInt(alphaID, 10)
			if mode >= rest.Mode4 {
				orgUsersReadScopeAttr = "uid"
				orgUsersReadScopeID = alphaResp.Result.UID
			}
			scopedUser := createUser(t, helper,
				"scoped-search-user",
				org.RoleEditor,
				[]resourcepermissions.SetResourcePermissionCommand{
					{
						Actions:           []string{accesscontrol.ActionUsersRead},
						Resource:          "global.users",
						ResourceAttribute: "id",
						ResourceID:        strconv.FormatInt(alphaID, 10),
					},
					{
						Actions:           []string{accesscontrol.ActionOrgUsersRead},
						Resource:          "users",
						ResourceAttribute: orgUsersReadScopeAttr,
						ResourceID:        orgUsersReadScopeID,
					},
				},
			)

			require.Eventually(t, func() bool {
				rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User: helper.Org1.Admin, Method: "GET", Path: "/api/users/search?query=authz&perpage=100",
				}, &searchUsersResponse{})
				return rsp.Result != nil && len(rsp.Result.Users) == 2
			}, 10*time.Second, 10*time.Millisecond, "created users should be searchable")

			t.Run("server admin sees all users via the K8s redirect", func(t *testing.T) {
				rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Admin,
					Method: "GET",
					Path:   "/api/users/search?perpage=100",
				}, &searchUsersResponse{})
				require.Equal(t, 200, rsp.Response.StatusCode, "body: %s", string(rsp.Body))

				logins := make([]string, 0, len(rsp.Result.Users))
				for _, u := range rsp.Result.Users {
					logins = append(logins, u.Login)
				}
				require.Contains(t, logins, "alpha-authz", "server admin should see alpha-authz; got: %v", logins)
				require.Contains(t, logins, "beta-authz", "server admin should see beta-authz; got: %v", logins)
			})

			t.Run("editor without users:read is denied at the route gate", func(t *testing.T) {
				// Org1.Editor holds org.users:read but no users:read. The
				// /api/users/search route gate requires ActionUsersRead, so it
				// 403s before reaching the K8s redirect or the bleve filter.
				rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   helper.Org1.Editor,
					Method: "GET",
					Path:   "/api/users/search",
				}, &searchUsersResponse{})
				require.Equal(t, 403, rsp.Response.StatusCode, "body: %s", string(rsp.Body))
			})

			t.Run("org reader can resolve membership directly", func(t *testing.T) {
				reader := createUser(t, helper, "membership-reader", org.RoleViewer,
					[]resourcepermissions.SetResourcePermissionCommand{{
						Actions:  []string{accesscontrol.ActionOrgUsersRead},
						Resource: "users", ResourceAttribute: orgUsersReadScopeAttr, ResourceID: orgUsersReadScopeID,
					}})
				for _, filter := range []string{"userUid=" + alphaResp.Result.UID, "userId=" + strconv.FormatInt(alphaID, 10)} {
					rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
						User:   reader,
						Method: "GET",
						Path:   "/api/org/users?" + filter + "&accesscontrol=true",
					}, &[]org.OrgUserDTO{})
					require.Equal(t, 200, rsp.Response.StatusCode, "body: %s", string(rsp.Body))
					require.Len(t, *rsp.Result, 1)
					member := (*rsp.Result)[0]
					require.Equal(t, alphaResp.Result.UID, member.UID)
					require.Equal(t, "Viewer", member.Role)
					require.True(t, member.AccessControl[accesscontrol.ActionOrgUsersRead])
					require.False(t, member.AccessControl[accesscontrol.ActionOrgUsersWrite])
				}
				denied := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User: reader, Method: "GET",
					Path: "/api/org/users?userUid=" + betaResp.Result.UID,
				}, &map[string]any{})
				require.Equal(t, 403, denied.Response.StatusCode, "body: %s", string(denied.Body))
			})

			t.Run("scoped users:read returns only the allowed user", func(t *testing.T) {
				rsp := apiserver.DoRequest(t, helper.Environment, apiserver.RequestParams{
					User:   scopedUser,
					Method: "GET",
					Path:   "/api/users/search?perpage=100",
				}, &searchUsersResponse{})
				require.Equal(t, 200, rsp.Response.StatusCode, "body: %s", string(rsp.Body))

				logins := make([]string, 0, len(rsp.Result.Users))
				for _, u := range rsp.Result.Users {
					logins = append(logins, u.Login)
				}
				require.Contains(t, logins, "alpha-authz", "scoped user should see their allowed target; got: %v", logins)
				require.NotContains(t, logins, "beta-authz", "scoped user must not see beta (users:read is scoped to alpha); got: %v", logins)
				require.Len(t, rsp.Result.Users, 1, "scoped user should see exactly one user; got: %v", logins)
			})
		})
	}
}
