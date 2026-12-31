package receivers

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/api/errors"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/grafana/grafana-app-sdk/resource"

	"github.com/grafana/grafana/apps/alerting/notifications/pkg/apis/alertingnotifications/v1beta1"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/resourcepermissions"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/tests/apis/alerting/notifications/common"
	"github.com/grafana/grafana/pkg/tests/apiserver"
	"github.com/grafana/grafana/pkg/util/testutil"
)

var NoReceiverIdentifier = resource.Identifier{
	Namespace: "default",
	Name:      "-",
}

func TestIntegrationReceiverAuthorizationTest(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	ctx := t.Context()
	helper := getTestHelper(t)

	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(webhook.Close)

	org1 := helper.Org1

	adminClient, err := v1beta1.NewReceiverClientFromGenerator(helper.ClientRegistry(helper.Org1.Admin))
	require.NoError(t, err)

	existingReceiver, err := adminClient.Create(ctx, &v1beta1.Receiver{
		ObjectMeta: v1.ObjectMeta{
			Namespace: "default",
		},
		Spec: v1beta1.ReceiverSpec{
			Title: "test-receiver-1",
			Integrations: []v1beta1.ReceiverIntegration{
				{
					Type: "webhook", Version: "v1",
					Settings: map[string]any{"url": webhook.URL},
				},
			},
		},
	}, resource.CreateOptions{})
	require.NoError(t, err)

	alert := v1beta1.CreateReceiverIntegrationTestRequestAlert{
		Labels: map[string]string{
			"alertname": "test-alert",
		},
	}

	t.Run("should allow to test when provided permissions", func(t *testing.T) {
		testCases := []struct {
			name            string
			user            apiserver.User
			canTestNew      bool
			canTestExisting bool
		}{
			// region positive tests
			{
				name:            "basic editor",
				user:            org1.Editor,
				canTestNew:      true,
				canTestExisting: true,
			},
			{
				name:            "basic admin",
				user:            org1.Admin,
				canTestNew:      true,
				canTestExisting: true,
			},
			{
				name: "legacy test",
				user: func() apiserver.User {
					return helper.CreateUser(t, "legacyTester", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
						{
							Actions: []string{
								accesscontrol.ActionAlertingReceiversTest,
							},
						},
					})
				}(),
				canTestNew:      true,
				canTestExisting: false,
			},
			{
				name: "legacy test + reader",
				user: func() apiserver.User {
					return helper.CreateUser(t, "legacyTesterReader", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
						{
							Actions: []string{
								accesscontrol.ActionAlertingReceiversTest,
							},
						},
						{
							Actions:           []string{accesscontrol.ActionAlertingReceiversRead},
							Resource:          models.ScopeReceiversRoot,
							ResourceAttribute: "uid",
							ResourceID:        existingReceiver.Name,
						},
					})
				}(),
				canTestNew:      true,
				canTestExisting: true,
			},
			{
				name: "legacy notification writer",
				user: func() apiserver.User {
					return helper.CreateUser(t, "legacyWriter", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
						{
							Actions: []string{
								accesscontrol.ActionAlertingNotificationsRead,
								accesscontrol.ActionAlertingNotificationsWrite,
							},
						},
					})
				}(),
				canTestNew:      true,
				canTestExisting: true,
			},
			{
				name: "receiver creator + create-test",
				user: func() apiserver.User {
					return helper.CreateUser(t, "creatorAndTester", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
						{
							Actions: []string{accesscontrol.ActionAlertingReceiversCreate},
						},
						{
							Actions:           []string{accesscontrol.ActionAlertingReceiversTestCreate},
							Resource:          models.ScopeReceiversRoot,
							ResourceAttribute: "uid",
							ResourceID:        models.NewReceiverScopeID,
						},
					})
				}(),
				canTestNew:      true,
				canTestExisting: false,
			},
			{
				name: "receiver editor + tester",
				user: func() apiserver.User {
					return helper.CreateUser(t, "editorAndTester", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
						{
							Actions:           []string{accesscontrol.ActionAlertingReceiversRead, accesscontrol.ActionAlertingReceiversUpdate, accesscontrol.ActionAlertingReceiversTestCreate},
							Resource:          models.ScopeReceiversRoot,
							ResourceAttribute: "uid",
							ResourceID:        existingReceiver.Name,
						},
					})
				}(),
				canTestNew:      false,
				canTestExisting: true,
			},
			// endregion
			// region negative tests
			{
				name: "unauthorized",
				user: func() apiserver.User {
					return helper.CreateUser(t, "unauthorized", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{})
				}(),
			},
			{
				name: "basic reader",
				user: org1.Viewer,
			},
			{
				name: "legacy reader",
				user: func() apiserver.User {
					return helper.CreateUser(t, "legacyReader", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
						{
							Actions: []string{
								accesscontrol.ActionAlertingNotificationsRead,
							},
						},
					})
				}(),
			},
			{
				name: "reader",
				user: func() apiserver.User {
					return helper.CreateUser(t, "reader", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
						createWildcardPermission(accesscontrol.ActionAlertingReceiversRead),
					})
				}(),
			},
			{
				name: "receiver updater no test",
				user: func() apiserver.User {
					return helper.CreateUser(t, "updater-no-test", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
						createWildcardPermission(
							accesscontrol.ActionAlertingReceiversRead,
							accesscontrol.ActionAlertingReceiversUpdate,
						),
					})
				}(),
			},
			{
				name: "provisioning updater + test",
				user: func() apiserver.User {
					return helper.CreateUser(t, "provisioning-writer", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
						createWildcardPermission(
							accesscontrol.ActionAlertingNotificationsProvisioningRead,
							accesscontrol.ActionAlertingNotificationsProvisioningWrite,
							accesscontrol.ActionAlertingReceiversTestCreate,
						),
					})
				}(),
			},
			// endregion
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				client, err := v1beta1.NewReceiverClientFromGenerator(helper.ClientRegistry(tc.user))
				require.NoError(t, err)

				prefix := "cannot"
				if tc.canTestNew {
					prefix = "can"
				}
				t.Run(prefix+" test when no receiver name provided", func(t *testing.T) {
					resp, err := client.CreateReceiverIntegrationTest(ctx, NoReceiverIdentifier, v1beta1.CreateReceiverIntegrationTestRequest{
						Body: v1beta1.CreateReceiverIntegrationTestRequestBody{
							Integration: v1beta1.CreateReceiverIntegrationTestRequestIntegration{
								Type: "webhook",
								Settings: map[string]interface{}{
									"url": webhook.URL,
								},
							},
							Alert: alert,
						},
					})
					if tc.canTestNew {
						require.NoError(t, err)
					} else {
						d, _ := json.Marshal(resp)
						require.Truef(t, errors.IsForbidden(err), "Response %s", string(d))
					}
				})

				prefix = "cannot"
				if tc.canTestExisting {
					prefix = "can"
				}
				t.Run(prefix+" test integration when receiver name is provided", func(t *testing.T) {
					t.Run("and existing integration is tested", func(t *testing.T) {
						resp, err := client.CreateReceiverIntegrationTest(ctx, existingReceiver.GetStaticMetadata().Identifier(), v1beta1.CreateReceiverIntegrationTestRequest{
							Body: v1beta1.CreateReceiverIntegrationTestRequestBody{
								Integration: v1beta1.CreateReceiverIntegrationTestRequestIntegration(existingReceiver.Spec.Integrations[0]),
								Alert:       alert,
							},
						})
						if tc.canTestExisting {
							require.NoError(t, err)
						} else {
							d, _ := json.Marshal(resp)
							require.Truef(t, errors.IsForbidden(err), "Response %s", string(d))
						}
					})
					t.Run("and new integration is tested", func(t *testing.T) {
						resp, err := client.CreateReceiverIntegrationTest(ctx, existingReceiver.GetStaticMetadata().Identifier(), v1beta1.CreateReceiverIntegrationTestRequest{
							Body: v1beta1.CreateReceiverIntegrationTestRequestBody{
								Integration: v1beta1.CreateReceiverIntegrationTestRequestIntegration{
									Uid:  nil,
									Type: "webhook",
									Settings: map[string]interface{}{
										"url": webhook.URL,
									},
								},
								Alert: alert,
							},
						})
						if tc.canTestExisting {
							require.NoError(t, err)
						} else {
							d, _ := json.Marshal(resp)
							require.Truef(t, errors.IsForbidden(err), "Response %s", string(d))
						}
					})
				})
			})
		}
	})

	t.Run("should require protected:write permission if existing integration is tested", func(t *testing.T) {
		modified, err := adminClient.Get(ctx, existingReceiver.GetStaticMetadata().Identifier())
		require.NoError(t, err)

		modifiedIntegration := v1beta1.CreateReceiverIntegrationTestRequestIntegration(modified.Spec.Integrations[0])
		modifiedIntegration.Settings["url"] = webhook.URL + "/protected"

		request := v1beta1.CreateReceiverIntegrationTestRequest{
			Body: v1beta1.CreateReceiverIntegrationTestRequestBody{
				Integration: modifiedIntegration,
				Alert:       alert,
			},
		}

		noProtected := helper.CreateUser(t, "updater+no-protected", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
			{
				Actions:           []string{accesscontrol.ActionAlertingReceiversRead, accesscontrol.ActionAlertingReceiversUpdate, accesscontrol.ActionAlertingReceiversTestCreate},
				Resource:          models.ScopeReceiversRoot,
				ResourceAttribute: "uid",
				ResourceID:        existingReceiver.Name,
			},
		})
		client, err := v1beta1.NewReceiverClientFromGenerator(helper.ClientRegistry(noProtected))
		require.NoError(t, err)

		resp, err := client.CreateReceiverIntegrationTest(ctx, existingReceiver.GetStaticMetadata().Identifier(), request)

		var d []byte
		if resp != nil {
			d, _ = json.Marshal(resp)
		}
		assert.Truef(t, errors.IsForbidden(err), "Response %s", string(d))

		protected := helper.CreateUser(t, "updater+protected", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
			{
				Actions:           []string{accesscontrol.ActionAlertingReceiversRead, accesscontrol.ActionAlertingReceiversUpdate, accesscontrol.ActionAlertingReceiversTestCreate, accesscontrol.ActionAlertingReceiversUpdateProtected},
				Resource:          models.ScopeReceiversRoot,
				ResourceAttribute: "uid",
				ResourceID:        existingReceiver.Name,
			},
		})
		client, err = v1beta1.NewReceiverClientFromGenerator(helper.ClientRegistry(protected))
		require.NoError(t, err)

		_, err = client.CreateReceiverIntegrationTest(ctx, existingReceiver.GetStaticMetadata().Identifier(), request)
		require.NoError(t, err)
	})
}

func TestIntegrationTesting(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	ctx := t.Context()
	helper := getTestHelper(t)

	type request struct {
		path    string
		body    []byte
		headers map[string][]string
	}

	var (
		requestsMu sync.Mutex
		requests   []request
	)
	resetRequests := func() {
		requestsMu.Lock()
		defer requestsMu.Unlock()
		requests = nil
	}
	recordedRequests := func() []request {
		requestsMu.Lock()
		defer requestsMu.Unlock()
		return slices.Clone(requests)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rq := request{
			path:    r.URL.Path,
			body:    body,
			headers: maps.Clone(r.Header),
		}
		requestsMu.Lock()
		requests = append(requests, rq)
		requestsMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	assertRequest := func(t *testing.T, r request, urlPath, user, password string) {
		t.Helper()
		assert.Equal(t, urlPath, r.path)
		assert.Equal(t, []string{"Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))}, r.headers["Authorization"])
	}

	user := helper.CreateUser(t, "user", helper.Org1.OrgID, org.RoleNone, []resourcepermissions.SetResourcePermissionCommand{
		{
			Actions: []string{accesscontrol.ActionAlertingReceiversCreate},
		},
		{
			Actions:           []string{accesscontrol.ActionAlertingReceiversTestCreate},
			Resource:          models.ScopeReceiversRoot,
			ResourceAttribute: "uid",
			ResourceID:        models.NewReceiverScopeID,
		},
	})

	client, err := v1beta1.NewReceiverClientFromGenerator(helper.ClientRegistry(user))
	require.NoError(t, err)

	integration := v1beta1.ReceiverIntegration{
		Type:    "webhook",
		Version: "v1",
		Settings: map[string]interface{}{
			"url":      server.URL,
			"username": "user",
			"password": "secret-password",
		},
	}

	alert := v1beta1.CreateReceiverIntegrationTestRequestAlert{
		Labels: map[string]string{
			"alertname": "test-alert",
		},
	}

	t.Run("should be able to test a new receiver", func(t *testing.T) {
		resetRequests()
		result, err := client.CreateReceiverIntegrationTest(ctx, NoReceiverIdentifier,
			v1beta1.CreateReceiverIntegrationTestRequest{
				Body: v1beta1.CreateReceiverIntegrationTestRequestBody{
					Alert: alert,
					Integration: v1beta1.CreateReceiverIntegrationTestRequestIntegration{
						Type:     integration.Type,
						Version:  integration.Version,
						Settings: integration.Settings,
					},
				},
			})
		require.NoError(t, err)
		assert.Equal(t, v1beta1.CreateReceiverIntegrationTestBodyStatusSuccess, result.Status)
		requests := recordedRequests()
		require.Len(t, requests, 1)
		assertRequest(t, requests[0], "/", "user", "secret-password")
	})

	receiver, err := client.Create(ctx, &v1beta1.Receiver{
		ObjectMeta: v1.ObjectMeta{
			Namespace: "default",
		},
		Spec: v1beta1.ReceiverSpec{
			Title: "test-receiver-1",
			Integrations: []v1beta1.ReceiverIntegration{
				integration,
			},
		},
	}, resource.CreateOptions{})
	require.NoError(t, err)

	t.Run("should be able to test with changed settings", func(t *testing.T) {
		receiver, err := client.Get(ctx, receiver.GetStaticMetadata().Identifier())
		require.NoError(t, err)
		integration := v1beta1.CreateReceiverIntegrationTestRequestIntegration(receiver.Spec.Integrations[0])
		integration.Settings["url"] = server.URL + "/changed"
		integration.Settings["password"] = "new-super-secure"
		integration.SecureFields["password"] = false

		resetRequests()
		result, err := client.CreateReceiverIntegrationTest(ctx, receiver.GetStaticMetadata().Identifier(), v1beta1.CreateReceiverIntegrationTestRequest{
			Body: v1beta1.CreateReceiverIntegrationTestRequestBody{
				Alert:       alert,
				Integration: integration,
			},
		})
		require.NoError(t, err)
		assert.Equal(t, v1beta1.CreateReceiverIntegrationTestBodyStatusSuccess, result.Status)
		requests := recordedRequests()
		require.Len(t, requests, 1)
		assertRequest(t, requests[0], "/changed", "user", "new-super-secure")
	})

	t.Run("should be able to test a new integration for the existing receiver", func(t *testing.T) {
		resetRequests()
		result, err := client.CreateReceiverIntegrationTest(ctx, receiver.GetStaticMetadata().Identifier(), v1beta1.CreateReceiverIntegrationTestRequest{
			Body: v1beta1.CreateReceiverIntegrationTestRequestBody{
				Alert: alert,
				Integration: v1beta1.CreateReceiverIntegrationTestRequestIntegration{
					Type: "webhook",
					Settings: map[string]interface{}{
						"url":      server.URL + "/some-other",
						"username": "user1",
						"password": "test",
					},
				},
			},
		})
		require.NoError(t, err)
		assert.Equal(t, v1beta1.CreateReceiverIntegrationTestBodyStatusSuccess, result.Status)
		requests := recordedRequests()
		require.Len(t, requests, 1)
		assertRequest(t, requests[0], "/some-other", "user1", "test")
	})

	t.Run("should not be able to test", func(t *testing.T) {
		adminClient, err := v1beta1.NewReceiverClientFromGenerator(helper.ClientRegistry(helper.Org1.Admin))
		require.NoError(t, err)

		assertError := func(t *testing.T, predicate func(error) bool, resp *v1beta1.CreateReceiverIntegrationTestResponse, err error) {
			t.Helper()
			var d []byte
			if resp != nil {
				d, _ = json.Marshal(resp)
			}
			require.Truef(t, predicate(err), "Response %s", string(d))
		}

		t.Run("a new integration with UID specified", func(t *testing.T) {
			receiver, err := client.Get(ctx, receiver.GetStaticMetadata().Identifier())
			integration := v1beta1.CreateReceiverIntegrationTestRequestIntegration(receiver.Spec.Integrations[0])
			require.NoError(t, err)
			resetRequests()
			result, err := adminClient.CreateReceiverIntegrationTest(ctx, NoReceiverIdentifier, v1beta1.CreateReceiverIntegrationTestRequest{
				Body: v1beta1.CreateReceiverIntegrationTestRequestBody{
					Alert:       alert,
					Integration: integration,
				},
			})
			assertError(t, errors.IsBadRequest, result, err)
			assert.Empty(t, recordedRequests())
		})
		t.Run("an integration with not existing UID", func(t *testing.T) {
			resetRequests()
			result, err := adminClient.CreateReceiverIntegrationTest(ctx, receiver.GetStaticMetadata().Identifier(), v1beta1.CreateReceiverIntegrationTestRequest{
				Body: v1beta1.CreateReceiverIntegrationTestRequestBody{
					Alert: alert,
					Integration: v1beta1.CreateReceiverIntegrationTestRequestIntegration{
						Uid:  new("test-uid"),
						Type: "webhook",
						Settings: map[string]interface{}{
							"url":      server.URL + "/some-other",
							"username": "user1",
							"password": "test",
						},
					},
				},
			})
			assertError(t, errors.IsNotFound, result, err)
			assert.Empty(t, recordedRequests())
		})
		t.Run("a receiver that does not exist", func(t *testing.T) {
			resetRequests()
			result, err := adminClient.CreateReceiverIntegrationTest(ctx,
				resource.Identifier{
					Namespace: "default",
					Name:      "not-existing",
				},
				v1beta1.CreateReceiverIntegrationTestRequest{
					Body: v1beta1.CreateReceiverIntegrationTestRequestBody{
						Alert: alert,
						Integration: v1beta1.CreateReceiverIntegrationTestRequestIntegration{
							Uid:  new("test-uid"),
							Type: "webhook",
							Settings: map[string]interface{}{
								"url": server.URL,
							},
						},
					},
				})
			assertError(t, errors.IsNotFound, result, err)
		})
		t.Run("an integration that does not belong to receiver", func(t *testing.T) {
			receiver, err := client.Get(ctx, receiver.GetStaticMetadata().Identifier())
			require.NoError(t, err)
			receiver1Integration := v1beta1.CreateReceiverIntegrationTestRequestIntegration(receiver.Spec.Integrations[0])

			receiver2, err := client.Create(ctx, &v1beta1.Receiver{
				ObjectMeta: v1.ObjectMeta{
					Namespace: "default",
				},
				Spec: v1beta1.ReceiverSpec{
					Title:        "test-receiver-2",
					Integrations: []v1beta1.ReceiverIntegration{},
				},
			}, resource.CreateOptions{})
			require.NoError(t, err)

			result, err := client.CreateReceiverIntegrationTest(ctx, receiver2.GetStaticMetadata().Identifier(), v1beta1.CreateReceiverIntegrationTestRequest{
				Body: v1beta1.CreateReceiverIntegrationTestRequestBody{
					Alert:       alert,
					Integration: receiver1Integration,
				},
			})
			assertError(t, errors.IsNotFound, result, err)
		})
	})
}

func TestIntegrationTestingEmailValidation(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)
	t.Parallel()

	ctx := t.Context()
	helper := common.NewTestEnvironment(t, apiserver.Options{
		Configure: func(cfg *setting.Cfg) {
			cfg.UnifiedAlerting.LimitEmailToOrgMembers = true
		},
	})

	adminClient, err := v1beta1.NewReceiverClientFromGenerator(helper.ClientRegistry(helper.Org1.Admin))
	require.NoError(t, err)

	const emailAddress = "orgmember@example.com"

	req := v1beta1.CreateReceiverIntegrationTestRequest{
		Body: v1beta1.CreateReceiverIntegrationTestRequestBody{
			Integration: v1beta1.CreateReceiverIntegrationTestRequestIntegration{
				Type:    "email",
				Version: "v1",
				Settings: map[string]interface{}{
					"addresses": emailAddress,
				},
			},
			Alert: v1beta1.CreateReceiverIntegrationTestRequestAlert{
				Labels: map[string]string{"alertname": "test-alert"},
			},
		},
	}

	t.Run("test fails when email address is not an org member", func(t *testing.T) {
		_, err := adminClient.CreateReceiverIntegrationTest(ctx, NoReceiverIdentifier, req)
		require.Truef(t, errors.IsBadRequest(err), "expected bad request but got: %v", err)
	})

	helper.CreateUser(t, "orgmember", helper.Org1.OrgID, org.RoleViewer, []resourcepermissions.SetResourcePermissionCommand{})

	t.Run("test succeeds when email address belongs to an org member", func(t *testing.T) {
		_, err := adminClient.CreateReceiverIntegrationTest(ctx, NoReceiverIdentifier, req)
		require.NoError(t, err)
	})

	t.Run("test fails when email address belongs to a user in a different org", func(t *testing.T) {
		otherOrgID := helper.CreateOrg(t)
		otherOrgUser := helper.CreateUser(t, "otherorguser", otherOrgID, org.RoleViewer, []resourcepermissions.SetResourcePermissionCommand{})
		otherOrgEmail := otherOrgUser.Identity.GetEmail()
		require.NotEmpty(t, otherOrgEmail, "expected Org2 user to have a non-empty email")

		otherOrgReq := req
		otherOrgReq.Body.Integration.Settings = map[string]interface{}{"addresses": otherOrgEmail}

		_, err := adminClient.CreateReceiverIntegrationTest(ctx, NoReceiverIdentifier, otherOrgReq)
		require.Truef(t, errors.IsBadRequest(err), "expected bad request but got: %v", err)
	})
}
