package legacy_storage

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/grafana/alerting/definition"
	"github.com/grafana/alerting/notify"
	"github.com/grafana/alerting/notify/notifytest"
	"github.com/grafana/alerting/receivers/schema"
	"github.com/grafana/alerting/receivers/webhook"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
)

func TestReceiverInUse(t *testing.T) {
	result := isReceiverInUse("test", []*v1.Route{
		{
			Receiver: "not-test",
			Routes: []*v1.Route{
				{
					Receiver: "not-test",
				},
				{
					Receiver: "test",
				},
			},
		},
	})
	require.True(t, result)
	result = isReceiverInUse("test", []*v1.Route{
		{
			Receiver: "not-test",
			Routes: []*v1.Route{
				{
					Receiver: "not-test",
				},
				{
					Receiver: "not-test",
				},
			},
		},
	})
	require.False(t, result)
}

func TestDeleteReceiver(t *testing.T) {
	testCases := []struct {
		name        string
		receiverUID string
		assert      func(t *testing.T, rev *ConfigRevision)
	}{
		{
			name:        "should remove receiver if exists",
			receiverUID: string(v1.ReceiverUID("receiver1")),
			assert: func(t *testing.T, rev *ConfigRevision) {
				_, exists := rev.Config.Receivers[v1.ReceiverUID("receiver1")]
				require.False(t, exists)
			},
		},
		{
			name:        "should do nothing if receiver does not exist",
			receiverUID: string(v1.ReceiverUID("not-existing")),
			assert: func(t *testing.T, rev *ConfigRevision) {
				require.Equal(t, getConfigRevisionForTest(), rev)
			},
		},
		{
			name:        "should remove a receiver with multiple integrations",
			receiverUID: string(v1.ReceiverUID("dupe-receiver")),
			assert: func(t *testing.T, rev *ConfigRevision) {
				_, exists := rev.Config.Receivers[v1.ReceiverUID("dupe-receiver")]
				require.False(t, exists)
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rev := getConfigRevisionForTest()
			rev.DeleteReceiver(tc.receiverUID)
			tc.assert(t, rev)
		})
	}
}

func TestCreateReceiver(t *testing.T) {
	rawCfg := notifytest.AllKnownV1ConfigsForTesting[webhook.Type]
	cfgSchema, _ := notify.GetSchemaVersionForIntegration(webhook.Type, schema.V1)
	settings := map[string]any{}
	require.NoError(t, json.Unmarshal([]byte(rawCfg.Config), &settings))

	testCases := []struct {
		name           string
		receiver       *models.Receiver
		expectedError  error
		assertResponse func(t *testing.T, rev *ConfigRevision, receiver *models.Receiver)
	}{
		{
			name: "should error if receiver already exists by UID",
			receiver: &models.Receiver{
				UID:  string(v1.ReceiverUID("receiver1")),
				Name: "New receiver name",
			},
			expectedError: models.ErrReceiverUidExists,
		},
		{
			name: "should error if receiver already exists by name",
			receiver: &models.Receiver{
				UID:  "some-uid",
				Name: "receiver1",
			},
			expectedError: models.ErrReceiverInvalidBase,
		},
		{
			name: "should fail if integration UID is not valid",
			receiver: &models.Receiver{
				UID:  "some-uid",
				Name: "receiver",
				Integrations: []*models.Integration{
					{
						UID:      strings.Repeat("*", 256),
						Config:   cfgSchema,
						Settings: settings,
					},
				},
			},
			expectedError: models.ErrReceiverInvalidBase,
		},
		{
			name: "should fail if integration UID already exists",
			receiver: &models.Receiver{
				UID:  "some-uid",
				Name: "receiver",
				Integrations: []*models.Integration{
					{
						UID:      "integration-uid-1",
						Config:   cfgSchema,
						Settings: settings,
					},
				},
			},
			expectedError: models.ErrReceiverInvalidBase,
		},
		{
			name: "should add the receiver to configuration and set integrations UID",
			receiver: &models.Receiver{
				UID:     "some-uid",
				Name:    "receiver2",
				Manager: models.ProvenanceToManagerProperties(models.ProvenanceAPI),
				Integrations: []*models.Integration{
					{
						Config:   cfgSchema,
						Settings: settings,
					},
				},
				Origin: models.ResourceOriginGrafana,
			},
			expectedError: nil,
			assertResponse: func(t *testing.T, rev *ConfigRevision, receiver *models.Receiver) {
				t.Helper()
				_, exists := rev.Config.Receivers[v1.ReceiverUID("receiver2")]
				require.False(t, exists, "receiver was added to the configuration under named-generated UID")
				postable, exists := rev.Config.Receivers["some-uid"]
				require.True(t, exists, "receiver was not added to the configuration under its given UID")
				require.Len(t, postable.GrafanaManagedReceivers, 1)
				require.Equal(t, receiver.Name, postable.Name)
				require.NotEmpty(t, postable.GrafanaManagedReceivers[0].UID)
				require.JSONEq(t, string(postable.GrafanaManagedReceivers[0].Settings), rawCfg.Config)

				assert.Equal(t, models.ResourceOriginGrafana, receiver.Origin)
				assert.Equal(t, "some-uid", receiver.UID)
				assert.Equal(t, postable.GrafanaManagedReceivers[0].UID, receiver.Integrations[0].UID)
				assert.Equal(t, models.ProvenanceAPI, receiver.Provenance())
			},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rev := getConfigRevisionForTest()
			recv, err := rev.CreateReceiver(tc.receiver)
			if tc.expectedError != nil {
				require.ErrorIs(t, err, tc.expectedError)
				return
			}
			require.NoError(t, err)
			tc.assertResponse(t, rev, recv)
		})
	}
}

func TestUpdateReceiver(t *testing.T) {
	rawCfg := notifytest.AllKnownV1ConfigsForTesting[webhook.Type]
	cfgSchema, _ := notify.GetSchemaVersionForIntegration(webhook.Type, schema.V1)
	settings := map[string]any{}
	require.NoError(t, json.Unmarshal([]byte(rawCfg.Config), &settings))

	testCases := []struct {
		name           string
		receiver       *models.Receiver
		expectedError  error
		assertResponse func(t *testing.T, rev *ConfigRevision, receiver *models.Receiver)
	}{
		{
			name: "should error if receiver does not exists by UID",
			receiver: &models.Receiver{
				UID:  string(v1.ReceiverUID("receiver2")),
				Name: "receiver1",
			},
			expectedError: models.ErrReceiverNotFound,
		},
		{
			name: "should fail if integration UID is not valid",
			receiver: &models.Receiver{
				UID:  string(v1.ReceiverUID("receiver1")),
				Name: "receiver1",
				Integrations: []*models.Integration{
					{
						UID:      strings.Repeat("*", 256),
						Config:   cfgSchema,
						Settings: settings,
					},
				},
			},
			expectedError: models.ErrReceiverInvalidBase,
		},
		{
			name: "should fail if integration UID already exists",
			receiver: &models.Receiver{
				UID:  string(v1.ReceiverUID("receiver1")),
				Name: "receiver1",
				Integrations: []*models.Integration{
					{
						UID:      "integration-uid-2",
						Config:   cfgSchema,
						Settings: settings,
					},
				},
			},
			expectedError: models.ErrReceiverInvalidBase,
		},
		{
			name: "should update the existing receiver",
			receiver: &models.Receiver{
				UID:     string(v1.ReceiverUID("receiver1")),
				Name:    "receiver-new",
				Manager: models.ProvenanceToManagerProperties(models.ProvenanceAPI),
				Integrations: []*models.Integration{
					{
						Config:   cfgSchema,
						Settings: settings,
					},
				},
			},
			expectedError: nil,
			assertResponse: func(t *testing.T, rev *ConfigRevision, receiver *models.Receiver) {
				t.Helper()
				// Renaming no longer moves the entry: UID is independent of name and stays stable.
				postable, exists := rev.Config.Receivers[v1.ReceiverUID("receiver1")]
				require.True(t, exists, "the receiver should still be stored under its original (unchanged) UID")
				require.Equal(t, "receiver-new", postable.Name)
				require.NotContainsf(t, rev.Config.Receivers, string(v1.ReceiverUID("receiver-new")), "receiver was added to the configuration under named-generated UID")

				require.Len(t, postable.GrafanaManagedReceivers, 1)
				require.Equal(t, receiver.Name, postable.Name)
				require.NotEmpty(t, postable.GrafanaManagedReceivers[0].UID)
				require.JSONEq(t, string(postable.GrafanaManagedReceivers[0].Settings), rawCfg.Config)

				assert.Equal(t, postable.GrafanaManagedReceivers[0].UID, receiver.Integrations[0].UID)
				assert.Equal(t, string(v1.ReceiverUID("receiver1")), receiver.UID)
				assert.Equal(t, models.ProvenanceAPI, receiver.Provenance())
			},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rev := getConfigRevisionForTest()
			recv, err := rev.UpdateReceiver(tc.receiver)
			if tc.expectedError != nil {
				require.ErrorIs(t, err, tc.expectedError)
				return
			}
			require.NoError(t, err)
			tc.assertResponse(t, rev, recv)
		})
	}
}

func TestGetReceiver(t *testing.T) {
	rawCfg := notifytest.AllKnownV1ConfigsForTesting[webhook.Type]
	cfgSchema, _ := notify.GetSchemaVersionForIntegration(webhook.Type, schema.V1)
	settings := map[string]any{}
	require.NoError(t, json.Unmarshal([]byte(rawCfg.Config), &settings))

	t.Run("should return ErrReceiverNotFound if receiver does not exists", func(t *testing.T) {
		rev := getConfigRevisionForTest()
		_, err := rev.GetReceiver("not-found")
		require.ErrorIs(t, err, models.ErrReceiverNotFound)
	})

	t.Run("should return receiver if exists", func(t *testing.T) {
		expected := &models.Receiver{
			UID:     string(v1.ReceiverUID("receiver1")),
			Name:    "receiver1",
			Manager: models.ProvenanceToManagerProperties(models.ProvenanceAPI),
			Origin:  models.ResourceOriginGrafana,
			Version: "665b906a0c3b3676",
			Integrations: []*models.Integration{
				{
					UID:            "integration-uid-1",
					Config:         cfgSchema,
					Settings:       settings,
					SecureSettings: make(map[string]string),
				},
			},
		}
		rev := getConfigRevisionForTest()
		rev.AssignReceiverManagers(map[string]utils.ManagerProperties{
			"integration-uid-1": models.ProvenanceToManagerProperties(models.ProvenanceAPI),
		})
		result, err := rev.GetReceiver(string(v1.ReceiverUID("receiver1")))
		require.NoError(t, err)
		require.Equal(t, expected, result)
	})
}

func TestGetReceivers(t *testing.T) {
	rev := getConfigRevisionForTest()

	t.Run("should return all receivers with correct provenance", func(t *testing.T) {
		rev.AssignReceiverManagers(map[string]utils.ManagerProperties{
			"integration-uid-1": models.ProvenanceToManagerProperties(models.ProvenanceAPI),
			"integration-uid-2": models.ProvenanceToManagerProperties(models.ProvenanceFile),
		})
		receivers, err := rev.GetReceivers(nil)
		require.NoError(t, err)
		require.Len(t, receivers, len(rev.Config.Receivers))
		for _, r := range receivers {
			assert.Equalf(t, string(v1.ReceiverUID(r.Name)), r.UID, "receiver UID should be function of receiver name")
			assert.Equal(t, r.Origin, models.ResourceOriginGrafana)
			if r.Name == "receiver1" {
				assert.Equal(t, models.ProvenanceAPI, r.Provenance())
			} else if r.Name == "dupe-receiver" && r.Integrations[0].UID == "integration-uid-2" {
				assert.Equal(t, models.ProvenanceFile, r.Provenance())
			} else {
				assert.Empty(t, r.Provenance())
			}
		}
	})
	t.Run("should filter by names", func(t *testing.T) {
		receivers, err := rev.GetReceivers([]string{"not-found-1", "not-found-2"})
		require.NoError(t, err)
		require.Empty(t, receivers)
		receivers, err = rev.GetReceivers([]string{"receiver1"})
		require.NoError(t, err)
		require.Len(t, receivers, 1)
		expected, err := rev.GetReceiver(receivers[0].UID)
		require.NoError(t, err)
		require.Equal(t, expected, receivers[0])
	})
}

func TestAssignReceiverManagers(t *testing.T) {
	terraform := utils.ManagerProperties{Kind: utils.ManagerKindTerraform, Identity: "workspace"}

	t.Run("should assign the manager of the first integration with a provenance", func(t *testing.T) {
		rev := getConfigRevisionForTest()
		rev.AssignReceiverManagers(map[string]utils.ManagerProperties{
			"integration-uid-1": models.ProvenanceToManagerProperties(models.ProvenanceAPI),
			"integration-uid-2": {}, // unknown kind is skipped
			"integration-uid-3": terraform,
		})

		assert.Equal(t, utils.ManagerProperties{Kind: utils.ManagerKindClassicAPI}, rev.Config.Receivers[v1.ReceiverUID("receiver1")].Manager) //nolint:staticcheck
		assert.Equal(t, models.ProvenanceAPI, rev.Config.Receivers[v1.ReceiverUID("receiver1")].Provenance())
		assert.Equal(t, terraform, rev.Config.Receivers[v1.ReceiverUID("dupe-receiver")].Manager)
		assert.Equal(t, models.ProvenanceAPI, rev.Config.Receivers[v1.ReceiverUID("dupe-receiver")].Provenance())

		// The manager is carried over to the domain receiver.
		r, err := rev.GetReceiver(string(v1.ReceiverUID("dupe-receiver")))
		require.NoError(t, err)
		assert.Equal(t, terraform, r.Manager)
		assert.Equal(t, models.ProvenanceAPI, r.Provenance())
	})

	t.Run("receivers without a stored manager have no manager", func(t *testing.T) {
		rev := getConfigRevisionForTest()
		stale := rev.Config.Receivers[v1.ReceiverUID("receiver1")]
		stale.Manager = models.ProvenanceToManagerProperties(models.ProvenanceFile)
		rev.Config.Receivers[v1.ReceiverUID("receiver1")] = stale

		rev.AssignReceiverManagers(nil)

		for _, uid := range []v1.ResourceUID{v1.ReceiverUID("receiver1"), v1.ReceiverUID("dupe-receiver")} {
			assert.Equal(t, utils.ManagerProperties{}, rev.Config.Receivers[uid].Manager)
			assert.Equal(t, models.ProvenanceNone, rev.Config.Receivers[uid].Provenance())
		}
	})

	t.Run("an integration with a provenance wins over managers that map to none", func(t *testing.T) {
		plugin := utils.ManagerProperties{Kind: utils.ManagerKindPlugin, Identity: "my-plugin"}
		grafana := utils.ManagerProperties{Kind: utils.ManagerKindGrafana, Identity: "grafana"}
		classicFile := models.ProvenanceToManagerProperties(models.ProvenanceFile)
		fileProvisioning := utils.ManagerProperties{Kind: utils.ManagerKindFileProvisioning, Identity: "bootstrap"}

		// dupe-receiver has integration-uid-2 followed by integration-uid-3.
		testCases := []struct {
			name           string
			first, second  utils.ManagerProperties
			wantManager    utils.ManagerProperties
			wantProvenance models.Provenance
		}{
			{"plugin then classic file", plugin, classicFile, classicFile, models.ProvenanceFile},
			{"plugin then file-provisioning", plugin, fileProvisioning, fileProvisioning, models.ProvenanceFile},
			{"grafana then file-provisioning", grafana, fileProvisioning, fileProvisioning, models.ProvenanceFile},
			{"plugin then terraform", plugin, terraform, terraform, models.ProvenanceAPI},
			{"file-provisioning then plugin", fileProvisioning, plugin, fileProvisioning, models.ProvenanceFile},
			{"only managers without a provenance keeps the first", plugin, grafana, plugin, models.ProvenanceNone},
			{"unknown then plugin", utils.ManagerProperties{}, plugin, plugin, models.ProvenanceNone},
		}
		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				rev := getConfigRevisionForTest()
				rev.AssignReceiverManagers(map[string]utils.ManagerProperties{
					"integration-uid-2": tc.first,
					"integration-uid-3": tc.second,
				})

				r, err := rev.GetReceiver(string(v1.ReceiverUID("dupe-receiver")))
				require.NoError(t, err)
				assert.Equal(t, tc.wantManager, r.Manager)
				assert.Equal(t, tc.wantProvenance, r.Provenance())
			})
		}
	})

	t.Run("imported receivers get the converted-prometheus manager", func(t *testing.T) {
		rev := getConfigRevisionForTest()
		r := rev.Config.Receivers[v1.ReceiverUID("receiver1")]
		require.Equal(t, utils.ManagerProperties{Kind: utils.ManagerKindClassicConvertedPrometheus}, //nolint:staticcheck
			GetReceiverManager(nil, &r, models.ResourceOriginImported))
	})
}

func TestReceiverNameUsedByRoutes(t *testing.T) {
	testCases := []struct {
		name           string
		receiverName   string
		expectedResult bool
	}{
		{
			name:           "should return true if receiver is used by the default route",
			receiverName:   "receiver1",
			expectedResult: true,
		},
		{
			name:           "should return true if receiver is used by a managed route",
			receiverName:   "receiver2",
			expectedResult: true,
		},
		{
			name:           "should return false if receiver is not used by any route",
			receiverName:   "nonexistent",
			expectedResult: false,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rev := getConfigRevisionForTest()
			result := rev.ReceiverNameUsedByRoutes(tc.receiverName)
			require.Equal(t, tc.expectedResult, result)
		})
	}
}

func TestReceiverUseByName(t *testing.T) {
	rev := getConfigRevisionForTest()
	rev.Config.AlertmanagerConfig.Route.Routes = append(rev.Config.AlertmanagerConfig.Route.Routes,
		&v1.Route{
			Routes: []*v1.Route{
				{
					Receiver: "receiver1",
				},
				{
					Receiver: "dupe-receiver",
				},
				{
					Receiver: "some-missing-receiver",
				},
			},
		})
	require.Equal(t, map[string]int{
		"":                      1, // some routes do not have receiver set
		"receiver1":             3,
		"receiver2":             1,
		"dupe-receiver":         1,
		"some-missing-receiver": 1,
	}, rev.ReceiverUseByName())
}

func TestRenameReceiverInRoutes(t *testing.T) {
	routeGen := func() *v1.Route {
		return &v1.Route{
			Receiver: "receiver1",
			Routes: []*v1.Route{
				{
					Receiver: "receiver1",
					Routes: []*v1.Route{
						{
							Receiver: "missing-receiver",
						},
					},
				},
				{
					Receiver: "dupe-receiver",
					Routes: []*v1.Route{
						{
							Receiver: "receiver1",
						},
					},
				},
			},
		}
	}
	rev := getConfigRevisionForTest()
	rev.Config.AlertmanagerConfig.Route.Routes = append(rev.Config.AlertmanagerConfig.Route.Routes, routeGen())
	rev.Config.ManagedRoutes = map[string]*v1.Route{
		"named_route": routeGen(),
	}

	t.Run("should do nothing if receiver is not used by routes ", func(t *testing.T) {
		result := rev.RenameReceiverInRoutes("not-found", "found")
		require.Empty(t, result)
		expected := map[string]int{
			"receiver1":        7,
			"missing-receiver": 2,
			"dupe-receiver":    2,
		}
		require.Equal(t, expected, rev.ReceiverUseByName())
	})

	t.Run("should rename all references", func(t *testing.T) {
		result := rev.RenameReceiverInRoutes("receiver1", "found")
		require.Equal(t, 4, result[rev.Config.AlertmanagerConfig.Route])
		require.Equal(t, 3, result[rev.Config.ManagedRoutes["named_route"]])
		expected := map[string]int{
			"found":            7,
			"missing-receiver": 2,
			"dupe-receiver":    2,
		}
		require.Equal(t, expected, rev.ReceiverUseByName())
	})
}

type opt func(*ConfigRevision)

func getConfigRevisionForTest(opts ...opt) *ConfigRevision {
	r := &ConfigRevision{
		Config: &v1.AMConfigV1{
			AlertmanagerConfig: v1.PostableApiAlertingConfig{
				Config: v1.Config{
					Route: &v1.Route{Receiver: "receiver1"},
				},
			},
			Receivers: v1.ReceiversFromSlice([]*v1.PostableApiReceiver{
				{
					Name: "receiver1",
					GrafanaManagedReceivers: []*v1.PostableGrafanaReceiver{
						{
							UID:      "integration-uid-1",
							Type:     "webhook",
							Settings: definition.RawMessage(notifytest.AllKnownV1ConfigsForTesting["webhook"].Config),
						},
					},
				},
				{
					Name: "dupe-receiver",
					GrafanaManagedReceivers: []*v1.PostableGrafanaReceiver{
						{
							UID:      "integration-uid-2",
							Type:     "webhook",
							Settings: definition.RawMessage(notifytest.AllKnownV1ConfigsForTesting["webhook"].Config),
						},
						{
							UID:      "integration-uid-3",
							Type:     "email",
							Settings: definition.RawMessage(notifytest.AllKnownV1ConfigsForTesting["email"].Config),
						},
					},
				},
			}),
			TimeIntervals: map[v1.ResourceUID]v1.TimeInterval{
				v1.TimeIntervalUID("time-interval-1"): {Title: "time-interval-1"},
				v1.TimeIntervalUID("mute-interval-1"): {Title: "mute-interval-1"},
			},
			ManagedRoutes: map[string]*v1.Route{
				"named_route": {Receiver: "receiver1"},
				"other_route": {Receiver: "receiver2"},
			},
		},
	}
	for _, o := range opts {
		o(r)
	}
	return r
}
