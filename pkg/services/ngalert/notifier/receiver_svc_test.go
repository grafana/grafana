package notifier

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/grafana/grafana/pkg/storage/legacysql"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	alertingModels "github.com/grafana/alerting/models"
	"github.com/grafana/alerting/receivers/line"
	"github.com/grafana/alerting/receivers/schema"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/accesscontrol/acimpl"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	ac "github.com/grafana/grafana/pkg/services/ngalert/accesscontrol"
	acfakes "github.com/grafana/grafana/pkg/services/ngalert/accesscontrol/fakes"
	"github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/routes"
	"github.com/grafana/grafana/pkg/services/ngalert/provisioning/validation"
	"github.com/grafana/grafana/pkg/services/ngalert/tests/fakes"
	"github.com/grafana/grafana/pkg/services/org"
	"github.com/grafana/grafana/pkg/services/secrets"
	"github.com/grafana/grafana/pkg/services/secrets/database"
	fake_secrets "github.com/grafana/grafana/pkg/services/secrets/fakes"
	"github.com/grafana/grafana/pkg/services/secrets/manager"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationReceiverService_GetReceiver(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	sqlStore := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	secretsService := manager.SetupTestService(t, database.ProvideSecretsStore(legacysql.NewDatabaseProvider(sqlStore)))

	redactedUser := &user.SignedInUser{OrgID: 1, Permissions: map[int64]map[string][]string{
		1: {
			accesscontrol.ActionAlertingNotificationsRead: nil,
		},
	}}

	t.Run("service gets receiver from AM config", func(t *testing.T) {
		sut := createReceiverServiceSut(t, secretsService)
		recv, err := sut.GetReceiver(t.Context(), string(v1.ReceiverUID("slack receiver")), false, redactedUser)
		require.NoError(t, err)
		require.Equal(t, "slack receiver", recv.Name)
		require.Len(t, recv.Integrations, 1)
		require.Equal(t, "UID2", recv.Integrations[0].UID)
	})

	t.Run("service returns error when receiver does not exist", func(t *testing.T) {
		sut := createReceiverServiceSut(t, secretsService)

		_, err := sut.GetReceiver(t.Context(), string(v1.ReceiverUID("receiver1")), false, redactedUser)
		require.ErrorIs(t, err, models.ErrReceiverNotFound)
	})

	t.Run("when includeImported is true", func(t *testing.T) {
		t.Run("gets imported receivers", func(t *testing.T) {
			sut := createReceiverServiceSut(t, secretsService, withImportedIncluded)

			recv, err := sut.GetReceiver(t.Context(), string(v1.ReceiverUID("receiver1")), false, redactedUser)
			require.NoError(t, err)
			assert.Equal(t, models.ResourceOriginImported, recv.Origin)
			assert.Equal(t, "receiver1", recv.Name)
			assert.Equal(t, models.ProvenanceConvertedPrometheus, recv.Provenance())

			require.Len(t, recv.Integrations, 2)
		})

		t.Run("falls to only Grafana if cannot read imported receivers", func(t *testing.T) {
			sut := createReceiverServiceSut(t, secretsService, withImportedIncluded, withInvalidExtraConfig)
			_, err := sut.GetReceiver(t.Context(), string(v1.ReceiverUID("receiver1")), false, redactedUser)
			require.ErrorIs(t, err, models.ErrReceiverNotFound)
			_, err = sut.GetReceiver(t.Context(), string(v1.ReceiverUID("slack receiver")), false, redactedUser)
			require.NoError(t, err)
		})
	})
}

func TestIntegrationReceiverService_GetReceivers(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	sqlStore := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	secretsService := manager.SetupTestService(t, database.ProvideSecretsStore(legacysql.NewDatabaseProvider(sqlStore)))

	redactedUser := &user.SignedInUser{OrgID: 1, Permissions: map[int64]map[string][]string{
		1: {
			accesscontrol.ActionAlertingNotificationsRead: nil,
		},
	}}
	writer := &user.SignedInUser{OrgID: 1, Permissions: map[int64]map[string][]string{
		1: {
			accesscontrol.ActionAlertingNotificationsWrite: nil,
			accesscontrol.ActionAlertingNotificationsRead:  nil,
		},
	}}

	t.Run("finds a receiver by name after it was created with an independently-generated UID", func(t *testing.T) {
		sut := createReceiverServiceSut(t, secretsService)

		created, err := sut.CreateReceiver(t.Context(), &models.Receiver{
			Name:   "brand-new-receiver",
			Origin: models.ResourceOriginGrafana,
		}, 1, writer)
		require.NoError(t, err)
		require.NotEmpty(t, created.UID)

		recvs, err := sut.GetReceivers(t.Context(), multiQ(1, "brand-new-receiver"), redactedUser)
		require.NoError(t, err)
		require.Len(t, recvs, 1)
		require.Equal(t, created.UID, recvs[0].UID)
	})

	t.Run("service gets receivers from AM config", func(t *testing.T) {
		sut := createReceiverServiceSut(t, secretsService)

		Receivers, err := sut.GetReceivers(t.Context(), multiQ(1), redactedUser)
		require.NoError(t, err)
		require.Len(t, Receivers, 2)
		require.Equal(t, "grafana-default-email", Receivers[0].Name)
		require.Equal(t, "slack receiver", Receivers[1].Name)
	})

	t.Run("service filters receivers by name", func(t *testing.T) {
		sut := createReceiverServiceSut(t, secretsService)

		Receivers, err := sut.GetReceivers(t.Context(), multiQ(1, "slack receiver"), redactedUser)
		require.NoError(t, err)
		require.Len(t, Receivers, 1)
		require.Equal(t, "slack receiver", Receivers[0].Name)
	})

	t.Run("when includeImported is true", func(t *testing.T) {
		t.Run("returns imported receivers in the list", func(t *testing.T) {
			sut := createReceiverServiceSut(t, secretsService, withImportedIncluded)

			recvs, err := sut.GetReceivers(t.Context(), multiQ(1), redactedUser)
			require.NoError(t, err)
			require.Len(t, recvs, 5)
			names := make([]string, 0, len(recvs))
			for _, recv := range recvs {
				names = append(names, recv.Name)
			}
			expectedNames := []string{"grafana-default-email", "slack receiver", "receiver1", "empty receiver", "email-receiver"}
			assert.ElementsMatch(t, expectedNames, names)
		})

		t.Run("falls to only Grafana if cannot read imported receivers", func(t *testing.T) {
			sut := createReceiverServiceSut(t, secretsService, withImportedIncluded, withInvalidExtraConfig)
			recvs, err := sut.GetReceivers(t.Context(), multiQ(1), redactedUser)
			require.NoError(t, err)
			require.Len(t, recvs, 2)
		})
	})
}

func TestReceiverService_GetReceiverStatuses(t *testing.T) {
	var orgId int64 = 1
	secretsService := fake_secrets.NewFakeSecretsService()

	redactedUser := &user.SignedInUser{OrgID: orgId, Permissions: map[int64]map[string][]string{
		orgId: {
			accesscontrol.ActionAlertingNotificationsRead: nil,
		},
	}}

	allAMStatuses := []alertingModels.ReceiverStatus{
		{Name: "grafana-default-email", Active: true},
		{Name: "slack receiver", Active: true},
		{Name: "does not exist", Active: true},
	}

	t.Run("returns statuses for readable receivers, omitting names that don't exist", func(t *testing.T) {
		sut := createReceiverServiceSut(t, &secretsService, withAMReceiverStatuses(allAMStatuses...))

		result, err := sut.GetReceiverStatuses(t.Context(), orgId, redactedUser)
		require.NoError(t, err)
		require.ElementsMatch(t, []alertingModels.ReceiverStatus{
			{Name: "grafana-default-email", Active: true},
			{Name: "slack receiver", Active: true},
		}, result)
	})

	t.Run("omits statuses for names the user does not have permission to read", func(t *testing.T) {
		sut := createReceiverServiceSut(t, &secretsService, withAMReceiverStatuses(
			alertingModels.ReceiverStatus{Name: "grafana-default-email", Active: true},
			alertingModels.ReceiverStatus{Name: "slack receiver", Active: true},
		))

		limitedUser := &user.SignedInUser{OrgID: orgId, Permissions: map[int64]map[string][]string{
			orgId: {
				accesscontrol.ActionAlertingReceiversRead: {
					models.ScopeReceiversProvider.GetResourceScopeUID(string(v1.ReceiverUID("grafana-default-email"))),
				},
			},
		}}

		result, err := sut.GetReceiverStatuses(t.Context(), orgId, limitedUser)
		require.NoError(t, err)
		require.ElementsMatch(t, []alertingModels.ReceiverStatus{
			{Name: "grafana-default-email", Active: true},
		}, result)
	})

	t.Run("returns an empty slice when the Alertmanager reports no receivers", func(t *testing.T) {
		sut := createReceiverServiceSut(t, &secretsService, withAMReceiverStatuses())

		result, err := sut.GetReceiverStatuses(t.Context(), orgId, redactedUser)
		require.NoError(t, err)
		require.Empty(t, result)
	})

	t.Run("propagates errors from the Alertmanager status fetch", func(t *testing.T) {
		sut := createReceiverServiceSut(t, &secretsService)
		sut.amStatusFetcher = &fakeAMStatusFetcher{err: errors.New("boom")}

		_, err := sut.GetReceiverStatuses(t.Context(), orgId, redactedUser)
		require.ErrorContains(t, err, "boom")
	})
}

func TestIntegrationReceiverService_DecryptRedact(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	sqlStore := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	secretsService := manager.SetupTestService(t, database.ProvideSecretsStore(legacysql.NewDatabaseProvider(sqlStore)))

	getMethods := []string{"single", "multi"}

	readUser := &user.SignedInUser{
		OrgID: 1,
		Permissions: map[int64]map[string][]string{
			1: {accesscontrol.ActionAlertingNotificationsRead: nil},
		},
	}

	secretUser := &user.SignedInUser{
		OrgID: 1,
		Permissions: map[int64]map[string][]string{
			1: {
				accesscontrol.ActionAlertingNotificationsRead:    nil,
				accesscontrol.ActionAlertingReceiversReadSecrets: {models.ScopeReceiversAll},
			},
		},
	}

	for _, tc := range []struct {
		name    string
		decrypt bool
		user    identity.Requester
		err     string
	}{
		{
			name:    "service redacts receivers by default",
			decrypt: false,
			user:    readUser,
			err:     "",
		},
		{
			name:    "service returns error when trying to decrypt without permission",
			decrypt: true,
			user:    readUser,
			err:     "[alerting.unauthorized] user is not authorized to read any decrypted receiver",
		},
		{
			name:    "service decrypts receivers with permission",
			decrypt: true,
			user:    secretUser,
			err:     "",
		},
	} {
		origin := []struct {
			origin                models.ResourceOrigin
			receiver              string
			opts                  []createReceiverServiceSutOpt
			secureSettingKey      string
			decryptedSettingValue string
		}{
			{
				origin:                models.ResourceOriginImported,
				secureSettingKey:      "auth_password",
				decryptedSettingValue: "another-secret-password",
				receiver:              "email-receiver",
				opts: []createReceiverServiceSutOpt{
					withImportedIncluded,
				},
			},
			{
				origin:                models.ResourceOriginGrafana,
				secureSettingKey:      "url",
				decryptedSettingValue: "secure url",
				receiver:              "slack receiver",
			},
		}

		for _, method := range getMethods {
			t.Run(fmt.Sprintf("%s %s", tc.name, method), func(t *testing.T) {
				for _, o := range origin {
					t.Run(fmt.Sprintf("%s %s (%s)", tc.name, method, o.origin), func(t *testing.T) {
						sut := createReceiverServiceSut(t, secretsService, o.opts...)

						var res *models.Receiver
						var err error
						if method == "single" {
							res, err = sut.GetReceiver(t.Context(), string(v1.ReceiverUID(o.receiver)), tc.decrypt, tc.user)
						} else {
							q := multiQ(1, o.receiver)
							q.Decrypt = tc.decrypt
							var multiRes []*models.Receiver
							multiRes, err = sut.GetReceivers(t.Context(), q, tc.user)
							if tc.err == "" {
								require.Len(t, multiRes, 1)
								res = multiRes[0]
							}
						}
						if tc.err != "" {
							require.ErrorContains(t, err, tc.err)
							return
						}

						require.Equal(t, o.receiver, res.Name)
						require.Len(t, res.Integrations, 1)
						require.NoError(t, err)

						if tc.decrypt {
							require.Equal(t, o.decryptedSettingValue, res.Integrations[0].Settings[o.secureSettingKey])
							require.NotContains(t, res.Integrations[0].SecureSettings, o.secureSettingKey)
						} else {
							require.NotContains(t, res.Integrations[0].Settings, o.secureSettingKey)

							// Ensure the encrypted value exists and is not redacted or decrypted.
							require.NotEmpty(t, res.Integrations[0].SecureSettings[o.secureSettingKey])
							require.NotEqual(t, definitions.RedactedValue, res.Integrations[0].SecureSettings[o.secureSettingKey])
							require.NotEqual(t, o.decryptedSettingValue, res.Integrations[0].SecureSettings[o.secureSettingKey])
						}
					})
				}
			})
		}
	}
}

func TestReceiverService_Delete(t *testing.T) {
	secretsService := fake_secrets.NewFakeSecretsService()

	writer := &user.SignedInUser{OrgID: 1, Permissions: map[int64]map[string][]string{
		1: {
			accesscontrol.ActionAlertingNotificationsWrite: nil,
			accesscontrol.ActionAlertingNotificationsRead:  nil,
		},
	}}

	slackIntegration := models.IntegrationGen(models.IntegrationMuts.WithName("test receiver"), models.IntegrationMuts.WithValidConfig("slack"))()
	emailIntegration := models.IntegrationGen(models.IntegrationMuts.WithName("test receiver"), models.IntegrationMuts.WithValidConfig("email"))() // nolint:staticcheck // SA4006 false positive with new
	baseReceiver := models.ReceiverGen(models.ReceiverMuts.WithName("test receiver"), models.ReceiverMuts.WithIntegrations(slackIntegration))()

	for _, tc := range []struct {
		name             string
		user             identity.Requester
		deleteUID        string
		callerProvenance models.Provenance
		version          string
		storeSettings    map[models.AlertRuleKey]models.ContactPointRouting
		existing         *models.Receiver
		expectedErr      error
		opts             []createReceiverServiceSutOpt
	}{
		{
			name:      "service deletes receiver",
			user:      writer,
			deleteUID: baseReceiver.UID,
			existing:  new(baseReceiver.Clone()),
		},
		{
			name:      "service deletes receiver with multiple integrations",
			user:      writer,
			deleteUID: baseReceiver.UID,
			existing:  new(models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(slackIntegration, emailIntegration))),
		},
		{
			name:             "service deletes receiver with provenance",
			user:             writer,
			deleteUID:        baseReceiver.UID,
			callerProvenance: models.ProvenanceAPI,
			existing:         new(models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithProvenance(models.ProvenanceAPI), models.ReceiverMuts.WithIntegrations(slackIntegration, emailIntegration))),
		},
		{
			name:      "non-existing receiver doesn't fail",
			user:      writer,
			deleteUID: "non-existent",
		},
		{
			name:        "delete receiver used by route fails",
			user:        writer,
			deleteUID:   string(v1.ReceiverUID("grafana-default-email")),
			version:     "4e43d5834c652a74", // Correct version for grafana-default-email.
			expectedErr: makeReceiverInUseErr(true, nil),
		},
		{
			name:      "delete receiver used by rule fails",
			user:      writer,
			deleteUID: baseReceiver.UID,
			existing:  new(baseReceiver.Clone()),
			storeSettings: map[models.AlertRuleKey]models.ContactPointRouting{
				{OrgID: 1, UID: "rule1"}: models.ContactPointRoutingGen(models.CPRMuts.WithReceiver(baseReceiver.Name))(),
			},
			expectedErr: makeReceiverInUseErr(false, []models.AlertRuleKey{{OrgID: 1, UID: "rule1"}}),
		},
		{
			name:             "delete provisioning provenance fails when caller is ProvenanceNone",
			user:             writer,
			deleteUID:        baseReceiver.UID,
			callerProvenance: models.ProvenanceNone,
			existing:         new(models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithProvenance(models.ProvenanceFile))),
			expectedErr:      validation.MakeErrProvenanceChangeNotAllowedWithReason(models.ProvenanceFile, models.ProvenanceNone, "transition is not allowed"),
		},
		{
			name:             "delete provisioning provenance fails when caller is a different type", // TODO: This should fail once we move from lenient to strict validation.
			user:             writer,
			deleteUID:        baseReceiver.UID,
			callerProvenance: models.ProvenanceFile,
			existing:         new(models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithProvenance(models.ProvenanceAPI))),
			// expectedErr:      validation.MakeErrProvenanceChangeNotAllowed(models.ProvenanceAPI, models.ProvenanceFile),
		},
		{
			name:        "delete receiver with optimistic version mismatch fails",
			user:        writer,
			deleteUID:   baseReceiver.UID,
			existing:    new(baseReceiver.Clone()),
			version:     "wrong version",
			expectedErr: models.ErrReceiverVersionConflict,
		},
		{
			name:        "delete of receiver with non-Grafana origin fails",
			user:        writer,
			deleteUID:   string(v1.ReceiverUID("empty receiver")),
			expectedErr: models.ErrReceiverOrigin,
			opts: []createReceiverServiceSutOpt{
				withImportedIncluded,
			},
		},
		{
			name:      "delete of receiver succeeds even with invalid imported config",
			user:      writer,
			deleteUID: baseReceiver.UID,
			existing:  new(baseReceiver.Clone()),
			opts: []createReceiverServiceSutOpt{
				withInvalidExtraConfig,
				withImportedIncluded,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeAlertRuleNotificationStore{}
			store.ListContactPointRoutingsFn = func(ctx context.Context, q models.ListContactPointRoutingsQuery) (map[models.AlertRuleKey]models.ContactPointRouting, error) {
				return tc.storeSettings, nil
			}
			sut := createReceiverServiceSut(t, &secretsService, tc.opts...)
			sut.ruleNotificationsStore = store

			if tc.existing != nil {
				created, err := sut.CreateReceiver(t.Context(), tc.existing, tc.user.GetOrgID(), tc.user)
				require.NoError(t, err)

				if tc.version == "" {
					tc.version = created.Version
				}
			}

			err := sut.DeleteReceiver(t.Context(), tc.deleteUID, tc.callerProvenance, tc.version, tc.user.GetOrgID(), tc.user)
			if tc.expectedErr == nil {
				require.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, tc.expectedErr)
				return
			}
			// Ensure receiver saved to store is correct.
			_, err = sut.GetReceiver(t.Context(), tc.deleteUID, false, writer)
			assert.ErrorIs(t, err, models.ErrReceiverNotFound)

			provenances, err := sut.provisioningStore.GetProvenances(t.Context(), tc.user.GetOrgID(), (&definitions.EmbeddedContactPoint{}).ResourceType())
			require.NoError(t, err)
			assert.Len(t, provenances, 0)
		})
	}
}

func TestReceiverService_Create(t *testing.T) {
	secretsService := fake_secrets.NewFakeSecretsService()

	writer := &user.SignedInUser{OrgID: 1, Permissions: map[int64]map[string][]string{
		1: {
			accesscontrol.ActionAlertingNotificationsWrite: nil,
			accesscontrol.ActionAlertingNotificationsRead:  nil,
		},
	}}
	decryptUser := &user.SignedInUser{OrgID: 1, Permissions: map[int64]map[string][]string{
		1: {
			accesscontrol.ActionAlertingReceiversReadSecrets: {models.ScopeReceiversAll},
		},
	}}

	// Used to mark generated fields to replace during test runtime.
	generated := func(n int) string { return fmt.Sprintf("[GENERATED]%d", n) }
	isGenerated := func(s string) bool { return strings.HasPrefix(s, "[GENERATED]") }

	slackIntegration := models.IntegrationGen(models.IntegrationMuts.WithName("test receiver"), models.IntegrationMuts.WithValidConfig("slack"))()
	emailIntegration := models.IntegrationGen(models.IntegrationMuts.WithName("test receiver"), models.IntegrationMuts.WithValidConfig("email"))()
	lineIntegration := models.IntegrationGen(models.IntegrationMuts.WithName("test receiver"), models.IntegrationMuts.WithValidConfig(line.Type))()
	baseReceiver := models.ReceiverGen(models.ReceiverMuts.WithName("test receiver"), models.ReceiverMuts.WithIntegrations(slackIntegration))()

	for _, tc := range []struct {
		name                string
		user                identity.Requester
		receiver            models.Receiver
		expectedCreate      models.Receiver
		expectedStored      *v1.PostableApiReceiver
		expectedErr         error
		expectedProvenances map[string]models.Provenance
		opts                []createReceiverServiceSutOpt
	}{
		{
			name:                "service creates receiver",
			user:                writer,
			receiver:            baseReceiver.Clone(),
			expectedCreate:      models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.Encrypted(models.Base64Enrypt)),
			expectedProvenances: map[string]models.Provenance{slackIntegration.UID: models.ProvenanceNone},
		},
		{
			name:                "service creates receiver with multiple integrations",
			user:                writer,
			receiver:            models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(slackIntegration, emailIntegration)),
			expectedCreate:      models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(slackIntegration, emailIntegration), models.ReceiverMuts.Encrypted(models.Base64Enrypt)),
			expectedProvenances: map[string]models.Provenance{slackIntegration.UID: models.ProvenanceNone, emailIntegration.UID: models.ProvenanceNone},
		},
		{
			name:                "service creates receiver with provenance",
			user:                writer,
			receiver:            models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithProvenance(models.ProvenanceAPI), models.ReceiverMuts.WithIntegrations(slackIntegration, emailIntegration)),
			expectedCreate:      models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithProvenance(models.ProvenanceAPI), models.ReceiverMuts.WithIntegrations(slackIntegration, emailIntegration), models.ReceiverMuts.Encrypted(models.Base64Enrypt)),
			expectedProvenances: map[string]models.Provenance{slackIntegration.UID: models.ProvenanceAPI, emailIntegration.UID: models.ProvenanceAPI},
		},
		{
			name:        "existing receiver fails",
			user:        writer,
			receiver:    models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithName("grafana-default-email")),
			expectedErr: models.ErrReceiverExists,
		},
		{
			name: "create integration with empty UID generates a new UID",
			user: writer,
			receiver: models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration, models.IntegrationMuts.WithUID("")),
				models.CopyIntegrationWith(emailIntegration, models.IntegrationMuts.WithUID("")),
			)),
			expectedCreate: models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration, models.IntegrationMuts.WithUID(generated(0))), // Mark UIDs as generated so that test will insert generated UID.
				models.CopyIntegrationWith(emailIntegration, models.IntegrationMuts.WithUID(generated(1))),
			), models.ReceiverMuts.Encrypted(models.Base64Enrypt)),
			expectedProvenances: map[string]models.Provenance{generated(0): models.ProvenanceNone, generated(1): models.ProvenanceNone}, // Mark UIDs as generated so that test will insert generated UID.
		},
		{
			name:        "create receiver with non-Grafana origin fails",
			user:        writer,
			receiver:    models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithOrigin(models.ResourceOriginImported)),
			expectedErr: models.ErrReceiverOrigin,
		},
		{
			name: "create integration with invalid UID fails",
			user: writer,
			receiver: models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration, models.IntegrationMuts.WithUID("///@#$%^&*(")),
			)),
			expectedErr: models.ErrReceiverInvalidBase,
		},
		{
			name: "create integration with existing UID fails",
			user: writer,
			receiver: models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration, models.IntegrationMuts.WithUID("UID1")), // UID of grafana-default-email.
			)),
			expectedErr: models.ErrReceiverInvalidBase,
		},
		{
			name:        "create with invalid integration fails",
			user:        writer,
			receiver:    models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithInvalidIntegration("slack")),
			expectedErr: models.ErrReceiverInvalidBase,
		},
		{
			name: "create with case-only duplicate of secret field fails",
			user: writer,
			receiver: models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration, models.IntegrationMuts.AddSetting("TOKEN", "duplicate")),
			)),
			expectedErr: models.ErrReceiverInvalidBase,
		},
		{
			name: "create integration with no normal settings should not store nil settings",
			user: writer,
			receiver: models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(
				models.CopyIntegrationWith(lineIntegration,
					models.IntegrationMuts.WithSettings(
						map[string]any{ // Line is valid with only the single secure field "token", so Settings will be empty when saving.
							"token": "secret",
						},
					)),
			)),
			expectedCreate: models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(
				models.CopyIntegrationWith(lineIntegration,
					models.IntegrationMuts.WithSettings(
						map[string]any{}, // Empty settings, not nil.
					),
					models.IntegrationMuts.WithSecureSettings(
						map[string]string{
							"token": "c2VjcmV0", // base64 encoded "secret".
						},
					),
				),
			)),
			expectedStored: new(v1.NewReceiver(v1.ResourceUID(baseReceiver.UID), lineIntegration.Name, []*v1.PostableGrafanaReceiver{
				{
					UID:                   lineIntegration.UID,
					Name:                  lineIntegration.Name,
					Type:                  string(lineIntegration.Config.Type()),
					Version:               string(lineIntegration.Config.Version),
					DisableResolveMessage: lineIntegration.DisableResolveMessage,
					Settings:              definitions.RawMessage(`{}`), // Empty settings, not nil.
					SecureSettings: map[string]string{
						"token": "c2VjcmV0", // base64 encoded "secret".
					},
				},
			}, models.ProvenanceNone)),
		},
		{
			name:        "receiver with empty name fails",
			user:        writer,
			receiver:    models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithName("")),
			expectedErr: models.ErrReceiverInvalidBase,
		},
		{
			name:        "create with integration not in allowlist fails",
			user:        writer,
			receiver:    baseReceiver.Clone(),
			expectedErr: models.ErrReceiverInvalidBase,
			opts:        []createReceiverServiceSutOpt{withAllowedIntegrations(schema.EmailType)},
		},
		{
			name:                "create with integration in allowlist succeeds",
			user:                writer,
			receiver:            baseReceiver.Clone(),
			expectedCreate:      models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.Encrypted(models.Base64Enrypt)),
			expectedProvenances: map[string]models.Provenance{slackIntegration.UID: models.ProvenanceNone},
			opts:                []createReceiverServiceSutOpt{withAllowedIntegrations(schema.SlackType)},
		},
		{
			name:        "create with multiple integrations rejects when any is not in allowlist",
			user:        writer,
			receiver:    models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(slackIntegration, emailIntegration)),
			expectedErr: models.ErrReceiverInvalidBase,
			opts:        []createReceiverServiceSutOpt{withAllowedIntegrations(schema.SlackType)},
		},
		{
			name:     "should be able to create receiver with the same name as imported ones",
			user:     writer,
			receiver: models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithName("receiver1")),
			expectedCreate: models.CopyReceiverWith(baseReceiver,
				models.ReceiverMuts.Encrypted(models.Base64Enrypt),
				models.ReceiverMuts.WithName("receiver1"),
			),
			expectedProvenances: map[string]models.Provenance{slackIntegration.UID: models.ProvenanceNone},
			opts:                []createReceiverServiceSutOpt{withImportedIncluded},
		},
		{
			name:           "with email integration and allowed emails should not fail",
			user:           writer,
			receiver:       models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(emailIntegration)),
			expectedCreate: models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(emailIntegration)),
			opts:           []createReceiverServiceSutOpt{withEmailValidator(NewFakeEmailValidator(t, nil))},
		},
		{
			name:        "with email integration and not allowed emails should fail",
			user:        writer,
			receiver:    models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(emailIntegration)),
			expectedErr: models.ErrReceiverInvalidBase,
			opts:        []createReceiverServiceSutOpt{withEmailValidator(NewFakeEmailValidator(t, fmt.Errorf("email validation failed")))},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sut := createReceiverServiceSut(t, &secretsService, tc.opts...)

			created, err := sut.CreateReceiver(t.Context(), &tc.receiver, tc.user.GetOrgID(), tc.user)
			if tc.expectedErr == nil {
				require.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, tc.expectedErr)
				return
			}

			// First verify generated UIDs. We can't compare set them directly in expected because they are generated,
			// so we ensure that all empty UIDs in expectedUpdate are not empty in updated.
			generatedUIDs := make(map[string]string)
			for i, integration := range tc.expectedCreate.Integrations {
				if isGenerated(integration.UID) {
					// Check that the UID was, in fact, generated.
					if created.Integrations[i].UID != "" {
						generatedUIDs[integration.UID] = created.Integrations[i].UID
						// This ensures the following assert.Equal will pass for this generated field.
						integration.UID = created.Integrations[i].UID
					}
				}
			}
			if len(generatedUIDs) > 0 {
				// Set UIDs in expected provenance.
				for k, v := range tc.expectedProvenances {
					if gen, ok := generatedUIDs[k]; ok {
						tc.expectedProvenances[gen] = v
						delete(tc.expectedProvenances, k)
					}
				}
			}

			tc.expectedCreate.Version = receiverFingerprintCompat(t, &tc.expectedCreate)

			assert.Equal(t, tc.expectedCreate, *created)

			// Ensure receiver saved to store is correct.
			stored, err := sut.GetReceiver(t.Context(), created.UID, true, decryptUser)
			require.NoError(t, err)
			decrypted := models.CopyReceiverWith(tc.expectedCreate, models.ReceiverMuts.Decrypted(models.Base64Decrypt))
			decrypted.Version = tc.expectedCreate.Version // Version is calculated before decryption.
			assert.Equal(t, decrypted, *stored)

			if tc.expectedProvenances != nil {
				provenances, err := sut.provisioningStore.GetProvenances(t.Context(), tc.user.GetOrgID(), (&definitions.EmbeddedContactPoint{}).ResourceType())
				require.NoError(t, err)
				assert.Equal(t, tc.expectedProvenances, provenances)
			}

			if tc.expectedStored != nil {
				revision, err := sut.cfgStore.Get(t.Context(), writer.GetOrgID())
				require.NoError(t, err)
				apiReceiver, ok := revision.Config.Receivers[tc.expectedStored.UID]
				if !ok {
					t.Fatalf("expected to find receiver %q in revision", tc.expectedStored.Name)
				}
				assert.Equal(t, tc.expectedStored, &apiReceiver)
			}
		})
	}
}

func TestReceiverService_Update(t *testing.T) {
	secretsService := fake_secrets.NewFakeSecretsService()

	writer := &user.SignedInUser{OrgID: 1, Permissions: map[int64]map[string][]string{
		1: {
			accesscontrol.ActionAlertingNotificationsWrite:       nil,
			accesscontrol.ActionAlertingNotificationsRead:        nil,
			accesscontrol.ActionAlertingReceiversUpdateProtected: {models.ScopeReceiversAll},
		},
	}}
	decryptUser := &user.SignedInUser{OrgID: 1, Permissions: map[int64]map[string][]string{
		1: {
			accesscontrol.ActionAlertingReceiversReadSecrets: {models.ScopeReceiversAll},
		},
	}}

	// Used to mark generated fields to replace during test runtime.
	generated := func(n int) string { return fmt.Sprintf("[GENERATED]%d", n) }
	isGenerated := func(s string) bool { return strings.HasPrefix(s, "[GENERATED]") }

	rm := models.ReceiverMuts
	im := models.IntegrationMuts
	slackIntegration := models.IntegrationGen(models.IntegrationMuts.WithName("test receiver"), models.IntegrationMuts.WithValidConfig("slack"))()
	emailIntegration := models.IntegrationGen(models.IntegrationMuts.WithName("test receiver"), models.IntegrationMuts.WithValidConfig("email"))()
	baseReceiver := models.ReceiverGen(models.ReceiverMuts.WithName("test receiver"), models.ReceiverMuts.WithIntegrations(slackIntegration))()

	for _, tc := range []struct {
		name                string
		user                identity.Requester
		receiver            models.Receiver
		version             string
		secureFields        map[string][]string
		existing            *models.Receiver
		expectedUpdate      models.Receiver
		expectedProvenances map[string]models.Provenance
		expectedErr         error
		opts                []createReceiverServiceSutOpt
	}{
		{
			name: "copies existing secure fields",
			user: writer,
			receiver: models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration, im.AddSetting("newField", "newValue"))),
			),
			secureFields: map[string][]string{slackIntegration.UID: {"token"}},
			existing: new(models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration,
					im.AddSecureSetting("token", "ZXhpc3RpbmdUb2tlbg=="), // This will get copied.
					im.AddSecureSetting("url", "ZXhpc3RpbmdVcmw="),       // This won't get copied.
				),
			))),
			expectedUpdate: models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration,
					im.AddSetting("newField", "newValue"),
					im.AddSecureSetting("token", "ZXhpc3RpbmdUb2tlbg==")),
			), rm.Encrypted(models.Base64Enrypt)),
			expectedProvenances: map[string]models.Provenance{slackIntegration.UID: models.ProvenanceNone},
		},
		{
			name: "encrypts previously unencrypted secure fields",
			user: writer,
			receiver: models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration, im.AddSetting("token", "unencryptedValue"))),
			),
			existing: new(models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration,
					im.AddSetting("token", "unencryptedValue"), // This will get encrypted.
				),
			))),
			expectedUpdate: models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration,
					im.AddSecureSetting("token", "dW5lbmNyeXB0ZWRWYWx1ZQ==")),
			), rm.Encrypted(models.Base64Enrypt)),
			expectedProvenances: map[string]models.Provenance{slackIntegration.UID: models.ProvenanceNone},
		},
		{
			// This test is important for covering the rare case when an existing field is marked as secure.
			// The UI will receive the field as secure and, if unchanged, will pass it back on update as a secureField instead of a Setting.
			name: "encrypts previously unencrypted secure fields when passed in as secureFields",
			user: writer,
			receiver: models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration, im.AddSetting("newField", "newValue"))),
			),
			secureFields: map[string][]string{slackIntegration.UID: {"token"}},
			existing: new(models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration,
					im.AddSetting("token", "unencryptedValue"), // This will get encrypted.
				),
			))),
			expectedUpdate: models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration,
					im.AddSetting("newField", "newValue"),
					im.AddSecureSetting("token", "dW5lbmNyeXB0ZWRWYWx1ZQ==")),
			), rm.Encrypted(models.Base64Enrypt)),
			expectedProvenances: map[string]models.Provenance{slackIntegration.UID: models.ProvenanceNone},
		},
		{
			name: "doesn't copy existing unsecure fields",
			user: writer,
			receiver: models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration, im.AddSetting("newField", "newValue"))),
			),
			secureFields: map[string][]string{slackIntegration.UID: {"somefield"}},
			existing: new(models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration,
					im.AddSetting("somefield", "somevalue"), // This won't get copied.
				),
			))),
			expectedUpdate: models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration,
					im.AddSetting("newField", "newValue")),
			), rm.Encrypted(models.Base64Enrypt)),
			expectedProvenances: map[string]models.Provenance{slackIntegration.UID: models.ProvenanceNone},
		},
		{
			name:     "creates new provenance when integration is added",
			user:     writer,
			receiver: models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(slackIntegration, emailIntegration), models.ReceiverMuts.WithProvenance(models.ProvenanceFile)),
			existing: new(models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(slackIntegration), models.ReceiverMuts.WithProvenance(models.ProvenanceFile))),
			expectedUpdate: models.CopyReceiverWith(baseReceiver,
				rm.WithIntegrations(slackIntegration, emailIntegration),
				models.ReceiverMuts.WithProvenance(models.ProvenanceFile),
				rm.Encrypted(models.Base64Enrypt)),
			expectedProvenances: map[string]models.Provenance{slackIntegration.UID: models.ProvenanceFile, emailIntegration.UID: models.ProvenanceFile},
		},
		{
			name:     "deletes old provenance when integration is removed",
			user:     writer,
			receiver: models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(slackIntegration), models.ReceiverMuts.WithProvenance(models.ProvenanceFile)),
			existing: new(models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(slackIntegration, emailIntegration), models.ReceiverMuts.WithProvenance(models.ProvenanceFile))),
			expectedUpdate: models.CopyReceiverWith(baseReceiver,
				rm.WithIntegrations(slackIntegration),
				models.ReceiverMuts.WithProvenance(models.ProvenanceFile),
				rm.Encrypted(models.Base64Enrypt)),
			expectedProvenances: map[string]models.Provenance{slackIntegration.UID: models.ProvenanceFile},
		},
		{
			name:        "changing provenance from something to None fails",
			user:        writer,
			receiver:    models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithProvenance(models.ProvenanceNone)),
			existing:    new(models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithProvenance(models.ProvenanceFile))),
			expectedErr: validation.MakeErrProvenanceChangeNotAllowedWithReason(models.ProvenanceFile, models.ProvenanceNone, "transition is not allowed"),
		},
		{
			name:     "changing provenance from one type to another fails", // TODO: This should fail once we move from lenient to strict validation.
			user:     writer,
			receiver: models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithProvenance(models.ProvenanceAPI)),
			existing: new(models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithProvenance(models.ProvenanceFile))),
			// expectedErr: validation.MakeErrProvenanceChangeNotAllowed(models.ProvenanceFile, models.ProvenanceAPI),
			expectedUpdate: models.CopyReceiverWith(baseReceiver,
				models.ReceiverMuts.WithProvenance(models.ProvenanceAPI),
				rm.Encrypted(models.Base64Enrypt)),
			expectedProvenances: map[string]models.Provenance{slackIntegration.UID: models.ProvenanceAPI},
		},
		{
			name:        "update receiver with optimistic version mismatch fails",
			user:        writer,
			receiver:    baseReceiver.Clone(),
			version:     "wrong version",
			existing:    new(baseReceiver.Clone()),
			expectedErr: models.ErrReceiverVersionConflict,
		},
		{
			name:        "update receiver that doesn't exist fails",
			user:        writer,
			receiver:    baseReceiver.Clone(),
			expectedErr: models.ErrReceiverNotFound,
		},
		{
			name:     "update that adds new integration generates a new UID",
			user:     writer,
			receiver: models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(slackIntegration, models.CopyIntegrationWith(emailIntegration, im.WithUID("")))),
			existing: new(baseReceiver.Clone()),
			expectedUpdate: models.CopyReceiverWith(baseReceiver,
				rm.WithIntegrations(slackIntegration, models.CopyIntegrationWith(emailIntegration, im.WithUID(generated(0)))), // Mark UID as generated so that test will insert generated UID.
				rm.Encrypted(models.Base64Enrypt)),
			expectedProvenances: map[string]models.Provenance{slackIntegration.UID: models.ProvenanceNone, generated(0): models.ProvenanceNone}, // Mark UID as generated so that test will insert generated UID.
		},
		{
			name:        "update with integration that has a UID that already exists fails",
			user:        writer,
			receiver:    models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(slackIntegration, models.CopyIntegrationWith(emailIntegration, im.WithUID(slackIntegration.UID)))),
			existing:    new(baseReceiver.Clone()),
			expectedErr: models.ErrReceiverInvalidBase,
		},
		{
			name:        "update with invalid integration fails",
			user:        writer,
			receiver:    models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithInvalidIntegration("slack")),
			existing:    new(baseReceiver.Clone()),
			expectedErr: models.ErrReceiverInvalidBase,
		},
		{
			name: "update with case-only duplicate of secret field fails",
			user: writer,
			receiver: models.CopyReceiverWith(baseReceiver, rm.WithIntegrations(
				models.CopyIntegrationWith(slackIntegration, im.AddSetting("TOKEN", "duplicate")),
			)),
			existing:    new(baseReceiver.Clone()),
			expectedErr: models.ErrReceiverInvalidBase,
		},
		{
			name:        "receivers with non-Grafana origin are not accepted",
			user:        writer,
			receiver:    models.CopyReceiverWith(baseReceiver, rm.WithOrigin(models.ResourceOriginImported)),
			existing:    new(baseReceiver.Clone()),
			expectedErr: models.ErrReceiverOrigin,
		},
		{
			name: "receivers of non-Grafana origin cannot be updated",
			user: writer,
			// The imported receiver this is meant to match has no persisted UID of its own - it's
			// looked up by its name-derived UID, same as any other imported/non-Grafana receiver.
			receiver:    models.CopyReceiverWith(baseReceiver, rm.WithName("receiver1"), rm.WithUID(string(v1.ReceiverUID("receiver1")))),
			expectedErr: models.ErrReceiverOrigin,
			opts:        []createReceiverServiceSutOpt{withImportedIncluded},
		},
		{
			name:           "update should not fail if imported cannot be included",
			user:           writer,
			receiver:       models.CopyReceiverWith(baseReceiver, rm.WithEmptyIntegrations()),
			existing:       new(models.CopyReceiverWith(baseReceiver)),
			expectedUpdate: models.CopyReceiverWith(baseReceiver, rm.WithEmptyIntegrations()),
			opts:           []createReceiverServiceSutOpt{withImportedIncluded, withInvalidExtraConfig},
		},
		{
			name:        "update with integration not in allowlist fails",
			user:        writer,
			receiver:    baseReceiver.Clone(),
			existing:    new(baseReceiver.Clone()),
			expectedErr: models.ErrReceiverInvalidBase,
			opts:        []createReceiverServiceSutOpt{withAllowedIntegrations(schema.EmailType)},
		},
		{
			name:                "update with integration in allowlist succeeds",
			user:                writer,
			receiver:            baseReceiver.Clone(),
			existing:            new(baseReceiver.Clone()),
			expectedUpdate:      models.CopyReceiverWith(baseReceiver, rm.Encrypted(models.Base64Enrypt)),
			expectedProvenances: map[string]models.Provenance{slackIntegration.UID: models.ProvenanceNone},
			opts:                []createReceiverServiceSutOpt{withAllowedIntegrations(schema.SlackType)},
		},
		{
			name:                "update with email integration and allowed emails should not fail",
			user:                writer,
			existing:            new(baseReceiver.Clone()),
			receiver:            models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(emailIntegration)),
			expectedUpdate:      models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(emailIntegration)),
			expectedProvenances: map[string]models.Provenance{emailIntegration.UID: models.ProvenanceNone},
			opts:                []createReceiverServiceSutOpt{withEmailValidator(NewFakeEmailValidator(t, nil))},
		},
		{
			name:        "update with email integration and not allowed emails should fail",
			user:        writer,
			existing:    new(baseReceiver.Clone()),
			receiver:    models.CopyReceiverWith(baseReceiver, models.ReceiverMuts.WithIntegrations(emailIntegration)),
			expectedErr: models.ErrReceiverInvalidBase,
			opts:        []createReceiverServiceSutOpt{withEmailValidator(NewFakeEmailValidator(t, fmt.Errorf("email validation failed")))},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sut := createReceiverServiceSut(t, &secretsService, tc.opts...)

			if tc.existing != nil {
				// Create route after receivers as they will be referenced.
				revision, err := sut.cfgStore.Get(t.Context(), tc.user.GetOrgID())
				require.NoError(t, err)
				created, err := revision.CreateReceiver(tc.existing)
				require.NoError(t, err)

				err = sut.cfgStore.Save(t.Context(), revision, tc.user.GetOrgID())
				require.NoError(t, err)

				for _, integration := range created.Integrations {
					target := definitions.EmbeddedContactPoint{UID: integration.UID}
					err = sut.provisioningStore.SetProvenance(t.Context(), &target, tc.user.GetOrgID(), created.Provenance())
					require.NoError(t, err)
				}

				if tc.version == "" {
					tc.version = created.Version
				}
			}

			tc.receiver.Version = tc.version
			updated, err := sut.UpdateReceiver(t.Context(), &tc.receiver, tc.secureFields, tc.user.GetOrgID(), tc.user)
			if tc.expectedErr == nil {
				require.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, tc.expectedErr)
				return
			}

			// First verify generated UIDs. We can't compare set them directly in expected because they are generated,
			// so we ensure that all empty UIDs in expectedUpdate are not empty in updated.
			generatedUIDs := make(map[string]string)
			for i, integration := range tc.expectedUpdate.Integrations {
				if isGenerated(integration.UID) {
					// Check that the UID was, in fact, generated.
					if updated.Integrations[i].UID != "" {
						generatedUIDs[integration.UID] = updated.Integrations[i].UID
						// This ensures the following assert.Equal will pass for this generated field.
						integration.UID = updated.Integrations[i].UID
					}
				}
			}
			if len(generatedUIDs) > 0 {
				// Set UIDs in expected provenance.
				for k, v := range tc.expectedProvenances {
					if gen, ok := generatedUIDs[k]; ok {
						tc.expectedProvenances[gen] = v
						delete(tc.expectedProvenances, k)
					}
				}
			}

			tc.expectedUpdate.Version = receiverFingerprintCompat(t, &tc.expectedUpdate)

			assert.Equal(t, tc.expectedUpdate, *updated)

			// Ensure receiver saved to store is correct.
			stored, err := sut.GetReceiver(t.Context(), updated.UID, true, decryptUser)
			require.NoError(t, err)
			decrypted := models.CopyReceiverWith(tc.expectedUpdate, models.ReceiverMuts.Decrypted(models.Base64Decrypt))
			decrypted.Version = tc.expectedUpdate.Version // Version is calculated before decryption.
			assert.Equal(t, decrypted, *stored)

			provenances, err := sut.provisioningStore.GetProvenances(t.Context(), tc.user.GetOrgID(), (&definitions.EmbeddedContactPoint{}).ResourceType())
			require.NoError(t, err)
			if tc.expectedProvenances == nil {
				tc.expectedProvenances = make(map[string]models.Provenance)
			}
			assert.Equal(t, tc.expectedProvenances, provenances)
		})
	}
}

func TestReceiverService_Update_HasUpdateProtectedError(t *testing.T) {
	writer := &user.SignedInUser{OrgID: 1}
	existing := models.ReceiverGen(models.ReceiverMuts.WithName("test receiver"),
		models.ReceiverMuts.WithIntegrations(models.IntegrationGen(models.IntegrationMuts.WithName("test receiver"), models.IntegrationMuts.WithValidConfig("slack"))()))()

	for _, tc := range []struct {
		name        string
		hasErr      error
		expectedErr string
	}{
		{name: "backend error is returned", hasErr: errors.New("boom"), expectedErr: "failed to check protected fields permission"},
		{name: "authorization error is treated as no permission", hasErr: ac.NewAuthorizationErrorGeneric("update protected")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sut := createReceiverServiceSut(t, fake_secrets.NewFakeSecretsService())
			revision, err := sut.cfgStore.Get(t.Context(), writer.GetOrgID())
			require.NoError(t, err)
			created, err := revision.CreateReceiver(&existing)
			require.NoError(t, err)
			require.NoError(t, sut.cfgStore.Save(t.Context(), revision, writer.GetOrgID()))

			sut.authz = &acfakes.FakeReceiverAccessService[*models.Receiver]{
				HasUpdateProtectedFunc: func(context.Context, identity.Requester, *models.Receiver) (bool, error) {
					return false, tc.hasErr
				},
			}

			// No protected field changes.
			_, err = sut.UpdateReceiver(t.Context(), created, nil, writer.GetOrgID(), writer)
			if tc.expectedErr != "" {
				require.ErrorIs(t, err, tc.hasErr)
				require.ErrorContains(t, err, tc.expectedErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestReceiverService_UpdateReceiverName(t *testing.T) {
	// This test is to ensure that the receiver name is updated in routes and notification settings when the name is changed.
	writer := &user.SignedInUser{OrgID: 1, Permissions: map[int64]map[string][]string{
		1: {
			accesscontrol.ActionAlertingNotificationsWrite: nil,
			accesscontrol.ActionAlertingNotificationsRead:  nil,
		},
	}}

	secretsService := fake_secrets.NewFakeSecretsService()
	receiverName := "grafana-default-email"
	newReceiverName := "new-name"
	slackIntegration := models.IntegrationGen(models.IntegrationMuts.WithName(receiverName), models.IntegrationMuts.WithValidConfig("slack"))()
	// UID must match the seeded "grafana-default-email" entry in defaultAlertmanagerConfigJSON,
	// which (having no persisted uid of its own) resolves to its name-derived UID on load.
	baseReceiver := models.ReceiverGen(models.ReceiverMuts.WithName(receiverName), models.ReceiverMuts.WithUID(string(v1.ReceiverUID(receiverName))), models.ReceiverMuts.WithIntegrations(slackIntegration))()
	baseReceiver.Version = "4e43d5834c652a74" // Correct version for grafana-default-email.
	baseReceiver.Name = newReceiverName       // Done here instead of in a mutator so we keep the same uid.

	t.Run("renames receiver and all its dependencies", func(t *testing.T) {
		ruleStore := &fakeAlertRuleNotificationStore{}
		sut := createReceiverServiceSut(t, &secretsService)
		sut.ruleNotificationsStore = ruleStore

		_, err := sut.UpdateReceiver(t.Context(), &baseReceiver, nil, writer.GetOrgID(), writer)
		require.NoError(t, err)

		assert.Equal(t, "RenameReceiverInNotificationSettings", ruleStore.Calls[0].Method)
		assert.Equal(t, writer.OrgID, ruleStore.Calls[0].Args[1])
		assert.Equal(t, receiverName, ruleStore.Calls[0].Args[2])
		assert.Equal(t, newReceiverName, ruleStore.Calls[0].Args[3])
		assert.NotNil(t, ruleStore.Calls[0].Args[4])
		assert.Falsef(t, ruleStore.Calls[0].Args[5].(bool), "dryrun expected to be false")

		// Ensure receiver name is updated in routes.
		revision, err := sut.cfgStore.Get(t.Context(), writer.GetOrgID())
		require.NoError(t, err)

		assert.Falsef(t, revision.ReceiverNameUsedByRoutes(receiverName), "old receiver name '%s' should not be used by routes", receiverName)
		assert.Truef(t, revision.ReceiverNameUsedByRoutes(newReceiverName), "new receiver name '%s' should be used by routes", newReceiverName)
	})

	t.Run("returns ErrReceiverDependentResourcesProvenance if route has different provenance status", func(t *testing.T) {
		sut := createReceiverServiceSut(t, &secretsService)
		provenanceStore := sut.provisioningStore.(*fakes.FakeProvisioningStore)
		provenanceStore.Records[1] = map[string]models.Provenance{
			(&definitions.Route{}).ResourceType(): models.ProvenanceFile,
		}

		ruleStore := &fakeAlertRuleNotificationStore{
			RenameReceiverInNotificationSettingsFn: func(ctx context.Context, orgID int64, old, new string, validate func(models.Provenance) bool, dryRun bool) ([]models.AlertRuleKey, []models.AlertRuleKey, error) {
				assertInTransaction(t, ctx)
				return nil, nil, nil
			},
		}
		sut.ruleNotificationsStore = ruleStore

		_, err := sut.UpdateReceiver(t.Context(), &baseReceiver, nil, writer.GetOrgID(), writer)
		require.ErrorIs(t, err, models.ErrReceiverDependentResourcesProvenance)

		require.Len(t, ruleStore.Calls, 1)
		assert.Equal(t, "RenameReceiverInNotificationSettings", ruleStore.Calls[0].Method)
		assert.Equal(t, writer.OrgID, ruleStore.Calls[0].Args[1])
		assert.Equal(t, receiverName, ruleStore.Calls[0].Args[2])
		assert.Equal(t, newReceiverName, ruleStore.Calls[0].Args[3])
		assert.NotNil(t, ruleStore.Calls[0].Args[4])
		assert.True(t, ruleStore.Calls[0].Args[5].(bool)) // still check if there are rules that have incompatible provenance
	})

	t.Run("returns ErrReceiverDependentResourcesProvenance if rules have different provenance status", func(t *testing.T) {
		sut := createReceiverServiceSut(t, &secretsService)

		ruleStore := &fakeAlertRuleNotificationStore{
			RenameReceiverInNotificationSettingsFn: func(ctx context.Context, orgID int64, old, new string, validate func(models.Provenance) bool, dryRun bool) ([]models.AlertRuleKey, []models.AlertRuleKey, error) {
				assertInTransaction(t, ctx)
				return nil, []models.AlertRuleKey{models.GenerateRuleKey(orgID)}, nil
			},
		}
		sut.ruleNotificationsStore = ruleStore

		_, err := sut.UpdateReceiver(t.Context(), &baseReceiver, nil, writer.GetOrgID(), writer)
		require.ErrorIs(t, err, models.ErrReceiverDependentResourcesProvenance)

		require.Len(t, ruleStore.Calls, 1)
		assert.Equal(t, "RenameReceiverInNotificationSettings", ruleStore.Calls[0].Method)
		assert.Equal(t, writer.OrgID, ruleStore.Calls[0].Args[1])
		assert.Equal(t, receiverName, ruleStore.Calls[0].Args[2])
		assert.Equal(t, newReceiverName, ruleStore.Calls[0].Args[3])
		assert.NotNil(t, ruleStore.Calls[0].Args[4])
		assert.Falsef(t, ruleStore.Calls[0].Args[5].(bool), "dryrun expected to be false")
	})

	t.Run("returns ErrReceiverInvalidBase if empty name", func(t *testing.T) {
		ruleStore := &fakeAlertRuleNotificationStore{}
		sut := createReceiverServiceSut(t, &secretsService)
		sut.ruleNotificationsStore = ruleStore
		baseReceiver.Name = ""

		_, err := sut.UpdateReceiver(t.Context(), &baseReceiver, nil, writer.GetOrgID(), writer)
		require.ErrorIs(t, err, models.ErrReceiverInvalidBase)
	})

	t.Run("can rename receiver to name that is already used by another receiver of different origin", func(t *testing.T) {
		ruleStore := &fakeAlertRuleNotificationStore{}
		sut := createReceiverServiceSut(t, &secretsService, withImportedIncluded)
		sut.ruleNotificationsStore = ruleStore

		newReceiverName = "receiver1"
		actual, err := sut.GetReceiver(t.Context(), string(v1.ReceiverUID(newReceiverName)), false, writer)
		require.NoError(t, err)
		require.Equal(t, models.ResourceOriginImported, actual.Origin)
		require.Equal(t, newReceiverName, actual.Name)
		require.NotEmpty(t, actual.Integrations)

		baseReceiver.Name = newReceiverName

		recv, err := sut.UpdateReceiver(t.Context(), &baseReceiver, nil, writer.GetOrgID(), writer)
		require.NoError(t, err)
		require.NotEqual(t, actual, recv)
		require.Equal(t, models.ResourceOriginGrafana, recv.Origin)

		grafanaManaged, err := sut.GetReceiver(t.Context(), recv.UID, false, writer)
		require.NoError(t, err)
		require.Equal(t, recv.Name, grafanaManaged.Name)
		require.Equal(t, models.ResourceOriginGrafana, grafanaManaged.Origin)
	})

	t.Run("cannot rename receiver to name that is already used by another receiver of same origin", func(t *testing.T) {
		ruleStore := &fakeAlertRuleNotificationStore{}
		sut := createReceiverServiceSut(t, &secretsService)
		sut.ruleNotificationsStore = ruleStore

		newReceiverName = "slack receiver"
		actual, err := sut.GetReceiver(t.Context(), string(v1.ReceiverUID(newReceiverName)), false, writer)
		require.NoError(t, err)
		require.Equal(t, models.ResourceOriginGrafana, actual.Origin)
		require.Equal(t, newReceiverName, actual.Name)
		require.NotEmpty(t, actual.Integrations)

		baseReceiver.Name = newReceiverName

		_, err = sut.UpdateReceiver(t.Context(), &baseReceiver, nil, writer.GetOrgID(), writer)
		require.ErrorIs(t, err, models.ErrReceiverInvalidBase)
		require.ErrorContains(t, err, "already exists")
	})
}

func TestReceiverService_validateNoDuplicateSecretFields(t *testing.T) {
	// The method does not depend on any ReceiverService state, only on the
	// integration schema lookup, so a zero value receiver is sufficient.
	rs := &ReceiverService{}

	cases := []struct {
		name        string
		integration string
		settings    map[string]any
		wantErr     string // empty means no error expected
	}{
		{
			name:        "canonical secret key passes",
			integration: "slack",
			settings:    map[string]any{"recipient": "#chan", "token": "secret"},
		},
		{
			name:        "single non-canonical secret key passes",
			integration: "slack",
			settings:    map[string]any{"recipient": "#chan", "TOKEN": "secret"},
		},
		{
			name:        "case-only duplicate at top level rejected",
			integration: "slack",
			settings:    map[string]any{"recipient": "#chan", "token": "a", "TOKEN": "b"},
			wantErr:     "duplicate keys found for secret field token",
		},
		{
			name:        "case-only duplicate at nested path rejected",
			integration: "webhook",
			settings: map[string]any{
				"url": "https://example.com",
				"hmacConfig": map[string]any{
					"secret": "a",
					"SECRET": "b",
				},
			},
			wantErr: "duplicate keys found for secret field hmacConfig.secret",
		},
		{
			name:        "case-only duplicate at parent segment rejected",
			integration: "webhook",
			settings: map[string]any{
				"url":        "https://example.com",
				"hmacConfig": map[string]any{"secret": "a"},
				"HMACCONFIG": map[string]any{"secret": "b"},
			},
			wantErr: "duplicate keys found for secret field hmacConfig.secret",
		},
		{
			name:        "secret path absent is no-op",
			integration: "slack",
			settings:    map[string]any{"recipient": "#chan"},
		},
		{
			name:        "non-map intermediate value does not panic",
			integration: "webhook",
			settings: map[string]any{
				"url":        "https://example.com",
				"hmacConfig": "not-a-map",
			},
		},
		{
			name:        "non-string leaf value does not panic",
			integration: "slack",
			settings:    map[string]any{"recipient": "#chan", "token": 12345},
		},
		{
			name:        "nil settings is no-op",
			integration: "slack",
			settings:    nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			integrationGenerator := models.IntegrationGen(models.IntegrationMuts.WithName(tc.name), models.IntegrationMuts.WithValidConfig(schema.IntegrationType(tc.integration)), models.IntegrationMuts.WithSettings(tc.settings))
			integration := integrationGenerator()
			err := rs.validateNoDuplicateSecretFields(integration.Config, integration.Settings)
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestReceiverServiceAC_Read(t *testing.T) {
	var orgId int64 = 1
	secretsService := fake_secrets.NewFakeSecretsService()

	admin := &user.SignedInUser{OrgID: orgId, OrgRole: org.RoleAdmin, Permissions: map[int64]map[string][]string{
		orgId: {
			accesscontrol.ActionAlertingNotificationsWrite: nil,
			accesscontrol.ActionAlertingNotificationsRead:  nil,
		},
	}}

	slackIntegration := models.IntegrationGen(models.IntegrationMuts.WithName("test receiver"), models.IntegrationMuts.WithValidConfig("slack"))
	emailIntegration := models.IntegrationGen(models.IntegrationMuts.WithName("test receiver"), models.IntegrationMuts.WithValidConfig("email"))
	recv1 := models.ReceiverGen(models.ReceiverMuts.WithName("receiver1"), models.ReceiverMuts.WithIntegrations(slackIntegration(), emailIntegration()))()
	recv2 := models.ReceiverGen(models.ReceiverMuts.WithName("receiver2"), models.ReceiverMuts.WithIntegrations(slackIntegration(), emailIntegration()))()
	recv3 := models.ReceiverGen(models.ReceiverMuts.WithName("receiver with a really long name that surpasses 40 characters"), models.ReceiverMuts.WithIntegrations(slackIntegration(), emailIntegration()))()
	allReceivers := func() []models.Receiver {
		return []models.Receiver{recv1, recv2, recv3}
	}
	testCases := []struct {
		name        string
		permissions map[string][]string
		existing    []models.Receiver

		visible                 []models.Receiver
		visibleWithProvisioning []models.Receiver
	}{
		{
			name:     "not authorized without permissions",
			existing: allReceivers(),
			visible:  nil,
		},
		{
			name:        "not authorized without receivers scope",
			permissions: map[string][]string{accesscontrol.ActionAlertingReceiversRead: nil},
			existing:    allReceivers(),
			visible:     nil,
		},
		{
			name:        "global legacy permissions - read all",
			permissions: map[string][]string{accesscontrol.ActionAlertingNotificationsRead: nil},
			existing:    allReceivers(),
			visible:     allReceivers(),
		},
		{
			name:        "global receivers permissions - read all",
			permissions: map[string][]string{accesscontrol.ActionAlertingReceiversRead: {models.ScopeReceiversAll}},
			existing:    allReceivers(),
			visible:     allReceivers(),
		},
		{
			name: "single receivers permissions - read some",
			permissions: map[string][]string{accesscontrol.ActionAlertingReceiversRead: {
				models.ScopeReceiversProvider.GetResourceScopeUID(recv1.UID),
				models.ScopeReceiversProvider.GetResourceScopeUID(recv3.UID),
			}},
			existing: allReceivers(),
			visible:  []models.Receiver{recv1, recv3},
		},
		{
			name:        "global receivers secret permissions - read all",
			permissions: map[string][]string{accesscontrol.ActionAlertingReceiversReadSecrets: {models.ScopeReceiversAll}},
			existing:    allReceivers(),
			visible:     allReceivers(),
		},
		{
			name: "single receivers secret permissions - read some",
			permissions: map[string][]string{accesscontrol.ActionAlertingReceiversReadSecrets: {
				models.ScopeReceiversProvider.GetResourceScopeUID(recv1.UID),
				models.ScopeReceiversProvider.GetResourceScopeUID(recv3.UID),
			}},
			existing: allReceivers(),
			visible:  []models.Receiver{recv1, recv3},
		},
		{
			name:                    "provisioning read applies to only provisioning",
			permissions:             map[string][]string{accesscontrol.ActionAlertingProvisioningRead: nil},
			existing:                allReceivers(),
			visible:                 nil,
			visibleWithProvisioning: allReceivers(),
		},
		{
			name:                    "provisioning read secrets applies to only provisioning",
			permissions:             map[string][]string{accesscontrol.ActionAlertingProvisioningReadSecrets: nil},
			existing:                allReceivers(),
			visible:                 nil,
			visibleWithProvisioning: allReceivers(),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			sut := createReceiverServiceSut(t, &secretsService)

			for _, recv := range tc.existing {
				_, err := sut.CreateReceiver(t.Context(), &recv, orgId, admin)
				require.NoError(t, err)
			}

			usr := &user.SignedInUser{OrgID: orgId, Permissions: map[int64]map[string][]string{
				orgId: tc.permissions,
			}}

			isVisible := func(uid string) bool {
				for _, recv := range tc.visible {
					if recv.UID == uid {
						return true
					}
				}
				return false
			}
			for _, recv := range allReceivers() {
				response, err := sut.GetReceiver(t.Context(), recv.UID, false, usr)
				if isVisible(recv.UID) {
					require.NoErrorf(t, err, "receiver '%s' should be visible, but isn't", recv.Name)
					assert.NotNil(t, response)
				} else {
					assert.ErrorIsf(t, err, ac.ErrAuthorizationBase, "receiver '%s' should not be visible, but is", recv.Name)
				}
			}

			isVisibleInProvisioning := func(uid string) bool {
				if tc.visibleWithProvisioning == nil {
					return isVisible(uid)
				}
				for _, recv := range tc.visibleWithProvisioning {
					if recv.UID == uid {
						return true
					}
				}
				return false
			}
			sut.authz = ac.NewReceiverAccess[*models.Receiver](acimpl.ProvideAccessControl(featuremgmt.WithFeatures()), true)
			for _, recv := range allReceivers() {
				response, err := sut.GetReceiver(t.Context(), recv.UID, false, usr)
				if isVisibleInProvisioning(recv.UID) {
					require.NoErrorf(t, err, "receiver '%s' should be visible, but isn't", recv.Name)
					assert.NotNil(t, response)
				} else {
					assert.ErrorIsf(t, err, ac.ErrAuthorizationBase, "receiver '%s' should not be visible, but is", recv.Name)
				}
			}
		})
	}
}

func TestReceiverServiceAC_Create(t *testing.T) {
	var orgId int64 = 1
	secretsService := fake_secrets.NewFakeSecretsService()

	slackIntegration := models.IntegrationGen(models.IntegrationMuts.WithName("test receiver"), models.IntegrationMuts.WithValidConfig("slack"))
	emailIntegration := models.IntegrationGen(models.IntegrationMuts.WithName("test receiver"), models.IntegrationMuts.WithValidConfig("email"))
	recv1 := models.ReceiverGen(models.ReceiverMuts.WithName("receiver1"), models.ReceiverMuts.WithIntegrations(slackIntegration(), emailIntegration()))()
	recv2 := models.ReceiverGen(models.ReceiverMuts.WithName("receiver2"), models.ReceiverMuts.WithIntegrations(slackIntegration(), emailIntegration()))()
	recv3 := models.ReceiverGen(models.ReceiverMuts.WithName("receiver with a really long name that surpasses 40 characters"), models.ReceiverMuts.WithIntegrations(slackIntegration(), emailIntegration()))()
	allReceivers := func() []models.Receiver {
		return []models.Receiver{recv1, recv2, recv3}
	}
	testCases := []struct {
		name        string
		permissions map[string][]string

		hasAccess []models.Receiver
	}{
		{
			name:      "not authorized without permissions",
			hasAccess: nil,
		},
		{
			name:        "global legacy permissions - authorized without read",
			permissions: map[string][]string{accesscontrol.ActionAlertingNotificationsWrite: nil},
			hasAccess:   allReceivers(),
		},
		{
			name:        "receivers permissions - authorized without read",
			permissions: map[string][]string{accesscontrol.ActionAlertingReceiversCreate: nil},
			hasAccess:   allReceivers(),
		},
		{
			name:        "global legacy permissions - create all",
			permissions: map[string][]string{accesscontrol.ActionAlertingNotificationsWrite: nil, accesscontrol.ActionAlertingNotificationsRead: nil},
			hasAccess:   allReceivers(),
		},
		{
			name:        "receivers permissions - create all",
			permissions: map[string][]string{accesscontrol.ActionAlertingReceiversCreate: nil, accesscontrol.ActionAlertingReceiversRead: nil},
			hasAccess:   allReceivers(),
		},
		{
			name: "receivers mixed global read permissions - create all",
			permissions: map[string][]string{
				accesscontrol.ActionAlertingReceiversCreate:   nil,
				accesscontrol.ActionAlertingNotificationsRead: nil,
			},
			hasAccess: allReceivers(),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			sut := createReceiverServiceSut(t, &secretsService)

			usr := &user.SignedInUser{OrgID: orgId, Permissions: map[int64]map[string][]string{
				orgId: tc.permissions,
			}}

			hasAccess := func(uid string) bool {
				for _, recv := range tc.hasAccess {
					if recv.UID == uid {
						return true
					}
				}
				return false
			}
			for _, recv := range allReceivers() {
				response, err := sut.CreateReceiver(t.Context(), &recv, orgId, usr)
				if hasAccess(recv.UID) {
					require.NoErrorf(t, err, "should have access to receiver '%s', but doesn't", recv.Name)
					assert.NotNil(t, response)
				} else {
					assert.ErrorIsf(t, err, ac.ErrAuthorizationBase, "should not have access to receiver '%s', but does", recv.Name)
				}
			}
		})
	}
}

func TestReceiverServiceAC_Update(t *testing.T) {
	var orgId int64 = 1
	secretsService := fake_secrets.NewFakeSecretsService()

	admin := &user.SignedInUser{OrgID: orgId, OrgRole: org.RoleAdmin, Permissions: map[int64]map[string][]string{
		orgId: {
			accesscontrol.ActionAlertingNotificationsWrite: nil,
			accesscontrol.ActionAlertingNotificationsRead:  nil,
		},
	}}

	slackIntegration := models.IntegrationGen(models.IntegrationMuts.WithName("test receiver"), models.IntegrationMuts.WithValidConfig("webhook"))
	emailIntegration := models.IntegrationGen(models.IntegrationMuts.WithName("test receiver"), models.IntegrationMuts.WithValidConfig("email"))
	recv1 := models.ReceiverGen(models.ReceiverMuts.WithName("receiver1"), models.ReceiverMuts.WithIntegrations(slackIntegration(), emailIntegration()))()
	recv2 := models.ReceiverGen(models.ReceiverMuts.WithName("receiver2"), models.ReceiverMuts.WithIntegrations(slackIntegration(), emailIntegration()))()
	recv3 := models.ReceiverGen(models.ReceiverMuts.WithName("receiver with a really long name that surpasses 40 characters"), models.ReceiverMuts.WithIntegrations(slackIntegration(), emailIntegration()))()
	allReceivers := func() []models.Receiver {
		return []models.Receiver{recv1, recv2, recv3}
	}
	testCases := []struct {
		name        string
		permissions map[string][]string
		existing    []models.Receiver
		incoming    []models.Receiver
		hasAccess   []models.Receiver
	}{
		{
			name:      "not authorized without permissions",
			existing:  allReceivers(),
			hasAccess: nil,
		},
		{
			name:        "not authorized without receivers scope",
			permissions: map[string][]string{accesscontrol.ActionAlertingReceiversUpdate: nil},
			existing:    allReceivers(),
			hasAccess:   nil,
		},
		{
			name:        "global legacy permissions - not authorized without read",
			permissions: map[string][]string{accesscontrol.ActionAlertingNotificationsWrite: nil},
			existing:    allReceivers(),
			hasAccess:   nil,
		},
		{
			name:        "global receivers permissions - not authorized without read",
			permissions: map[string][]string{accesscontrol.ActionAlertingReceiversUpdate: {models.ScopeReceiversAll}},
			existing:    allReceivers(),
			hasAccess:   nil,
		},
		{
			name: "single receivers permissions - not authorized without read",
			permissions: map[string][]string{accesscontrol.ActionAlertingReceiversUpdate: {
				models.ScopeReceiversProvider.GetResourceScopeUID(recv1.UID),
				models.ScopeReceiversProvider.GetResourceScopeUID(recv3.UID),
			}},
			existing:  allReceivers(),
			hasAccess: nil,
		},
		{
			name:        "global legacy permissions - update all",
			permissions: map[string][]string{accesscontrol.ActionAlertingNotificationsWrite: nil, accesscontrol.ActionAlertingNotificationsRead: nil},
			existing:    allReceivers(),
			hasAccess:   allReceivers(),
		},
		{
			name:        "global receivers permissions - update all",
			permissions: map[string][]string{accesscontrol.ActionAlertingReceiversUpdate: {models.ScopeReceiversAll}, accesscontrol.ActionAlertingReceiversRead: {models.ScopeReceiversAll}},
			existing:    allReceivers(),
			hasAccess:   allReceivers(),
		},
		{
			name: "single receivers permissions - update some",
			permissions: map[string][]string{
				accesscontrol.ActionAlertingReceiversUpdate: {
					models.ScopeReceiversProvider.GetResourceScopeUID(recv1.UID),
					models.ScopeReceiversProvider.GetResourceScopeUID(recv3.UID),
				},
				accesscontrol.ActionAlertingReceiversRead: {
					models.ScopeReceiversProvider.GetResourceScopeUID(recv1.UID),
					models.ScopeReceiversProvider.GetResourceScopeUID(recv3.UID),
				},
			},
			existing:  allReceivers(),
			hasAccess: []models.Receiver{recv1, recv3},
		},
		{
			name: "single receivers mixed read permissions - update some",
			permissions: map[string][]string{
				accesscontrol.ActionAlertingReceiversUpdate: {
					models.ScopeReceiversProvider.GetResourceScopeUID(recv1.UID),
					models.ScopeReceiversProvider.GetResourceScopeUID(recv3.UID),
				},
				accesscontrol.ActionAlertingReceiversRead: {
					models.ScopeReceiversProvider.GetResourceScopeUID(recv2.UID),
					models.ScopeReceiversProvider.GetResourceScopeUID(recv3.UID),
				},
			},
			existing:  allReceivers(),
			hasAccess: []models.Receiver{recv3},
		},
		{
			name: "single receivers mixed global read permissions - update some",
			permissions: map[string][]string{
				accesscontrol.ActionAlertingReceiversUpdate: {
					models.ScopeReceiversProvider.GetResourceScopeUID(recv1.UID),
					models.ScopeReceiversProvider.GetResourceScopeUID(recv3.UID),
				},
				accesscontrol.ActionAlertingNotificationsRead: nil,
			},
			existing:  allReceivers(),
			hasAccess: []models.Receiver{recv1, recv3},
		},
		{
			name: "protected fields modified without permission",
			permissions: map[string][]string{
				accesscontrol.ActionAlertingReceiversUpdate: {models.ScopeReceiversAll},
				accesscontrol.ActionAlertingReceiversRead:   {models.ScopeReceiversAll},
			},
			existing: []models.Receiver{
				recv1,
			},
			incoming: []models.Receiver{
				func() models.Receiver {
					f := recv1.Clone()
					f.Integrations[0].Settings["url"] = "https://example.com/new"
					return f
				}(),
			},
			hasAccess: nil,
		},
		{
			name: "protected fields modified with permission",
			permissions: map[string][]string{
				accesscontrol.ActionAlertingReceiversUpdate:          {models.ScopeReceiversAll},
				accesscontrol.ActionAlertingReceiversRead:            {models.ScopeReceiversAll},
				accesscontrol.ActionAlertingReceiversUpdateProtected: {models.ScopeReceiversAll},
			},
			existing: []models.Receiver{
				recv1,
			},
			incoming: []models.Receiver{
				func() models.Receiver {
					f := recv1.Clone()
					f.Integrations[0].Settings["url"] = "https://example.com/new"
					return f
				}(),
			},
			hasAccess: []models.Receiver{recv1},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			sut := createReceiverServiceSut(t, &secretsService)

			versions := map[string]string{}
			for _, recv := range tc.existing {
				created, err := sut.CreateReceiver(t.Context(), &recv, orgId, admin)
				require.NoError(t, err)
				versions[recv.UID] = created.Version
			}

			usr := &user.SignedInUser{OrgID: orgId, Permissions: map[int64]map[string][]string{
				orgId: tc.permissions,
			}}

			hasAccess := func(uid string) bool {
				for _, recv := range tc.hasAccess {
					if recv.UID == uid {
						return true
					}
				}
				return false
			}
			incoming := allReceivers()
			if tc.incoming != nil {
				incoming = tc.incoming
			}
			for _, recv := range incoming {
				clone := recv.Clone()
				clone.Version = versions[recv.UID]
				response, err := sut.UpdateReceiver(t.Context(), &clone, nil, orgId, usr)
				if hasAccess(clone.UID) {
					require.NoErrorf(t, err, "should have access to receiver '%s', but doesn't", clone.Name)
					assert.NotNil(t, response)
				} else {
					assert.ErrorIsf(t, err, ac.ErrAuthorizationBase, "should not have access to receiver '%s', but does", clone.Name)
				}
			}
		})
	}
}

func TestReceiverServiceAC_Delete(t *testing.T) {
	var orgId int64 = 1
	secretsService := fake_secrets.NewFakeSecretsService()

	admin := &user.SignedInUser{OrgID: orgId, OrgRole: org.RoleAdmin, Permissions: map[int64]map[string][]string{
		orgId: {
			accesscontrol.ActionAlertingNotificationsWrite: nil,
			accesscontrol.ActionAlertingNotificationsRead:  nil,
		},
	}}

	slackIntegration := models.IntegrationGen(models.IntegrationMuts.WithName("test receiver"), models.IntegrationMuts.WithValidConfig("slack"))
	emailIntegration := models.IntegrationGen(models.IntegrationMuts.WithName("test receiver"), models.IntegrationMuts.WithValidConfig("email"))
	recv1 := models.ReceiverGen(models.ReceiverMuts.WithName("receiver1"), models.ReceiverMuts.WithIntegrations(slackIntegration(), emailIntegration()))()
	recv2 := models.ReceiverGen(models.ReceiverMuts.WithName("receiver2"), models.ReceiverMuts.WithIntegrations(slackIntegration(), emailIntegration()))()
	recv3 := models.ReceiverGen(models.ReceiverMuts.WithName("receiver with a really long name that surpasses 40 characters"), models.ReceiverMuts.WithIntegrations(slackIntegration(), emailIntegration()))()
	allReceivers := func() []models.Receiver {
		return []models.Receiver{recv1, recv2, recv3}
	}
	testCases := []struct {
		name        string
		permissions map[string][]string
		existing    []models.Receiver

		hasAccess []models.Receiver
	}{
		{
			name:      "not authorized without permissions",
			existing:  allReceivers(),
			hasAccess: nil,
		},
		{
			name:        "not authorized without receivers scope",
			permissions: map[string][]string{accesscontrol.ActionAlertingReceiversDelete: nil},
			existing:    allReceivers(),
			hasAccess:   nil,
		},
		{
			name:        "global legacy permissions - not authorized without read",
			permissions: map[string][]string{accesscontrol.ActionAlertingNotificationsWrite: nil},
			existing:    allReceivers(),
			hasAccess:   nil,
		},
		{
			name:        "global receivers permissions - not authorized without read",
			permissions: map[string][]string{accesscontrol.ActionAlertingReceiversDelete: {models.ScopeReceiversAll}},
			existing:    allReceivers(),
			hasAccess:   nil,
		},
		{
			name: "single receivers permissions - not authorized without read",
			permissions: map[string][]string{accesscontrol.ActionAlertingReceiversDelete: {
				models.ScopeReceiversProvider.GetResourceScopeUID(recv1.UID),
				models.ScopeReceiversProvider.GetResourceScopeUID(recv3.UID),
			}},
			existing:  allReceivers(),
			hasAccess: nil,
		},
		{
			name:        "global legacy permissions - delete all",
			permissions: map[string][]string{accesscontrol.ActionAlertingNotificationsWrite: nil, accesscontrol.ActionAlertingNotificationsRead: nil},
			existing:    allReceivers(),
			hasAccess:   allReceivers(),
		},
		{
			name:        "global receivers permissions - delete all",
			permissions: map[string][]string{accesscontrol.ActionAlertingReceiversDelete: {models.ScopeReceiversAll}, accesscontrol.ActionAlertingReceiversRead: {models.ScopeReceiversAll}},
			existing:    allReceivers(),
			hasAccess:   allReceivers(),
		},
		{
			name: "single receivers permissions - delete some",
			permissions: map[string][]string{
				accesscontrol.ActionAlertingReceiversDelete: {
					models.ScopeReceiversProvider.GetResourceScopeUID(recv1.UID),
					models.ScopeReceiversProvider.GetResourceScopeUID(recv3.UID),
				},
				accesscontrol.ActionAlertingReceiversRead: {
					models.ScopeReceiversProvider.GetResourceScopeUID(recv1.UID),
					models.ScopeReceiversProvider.GetResourceScopeUID(recv3.UID),
				},
			},
			existing:  allReceivers(),
			hasAccess: []models.Receiver{recv1, recv3},
		},
		{
			name: "single receivers mixed read permissions - delete some",
			permissions: map[string][]string{
				accesscontrol.ActionAlertingReceiversDelete: {
					models.ScopeReceiversProvider.GetResourceScopeUID(recv1.UID),
					models.ScopeReceiversProvider.GetResourceScopeUID(recv3.UID),
				},
				accesscontrol.ActionAlertingReceiversRead: {
					models.ScopeReceiversProvider.GetResourceScopeUID(recv2.UID),
					models.ScopeReceiversProvider.GetResourceScopeUID(recv3.UID),
				},
			},
			existing:  allReceivers(),
			hasAccess: []models.Receiver{recv3},
		},
		{
			name: "single receivers mixed global read permissions - delete some",
			permissions: map[string][]string{
				accesscontrol.ActionAlertingReceiversDelete: {
					models.ScopeReceiversProvider.GetResourceScopeUID(recv1.UID),
					models.ScopeReceiversProvider.GetResourceScopeUID(recv3.UID),
				},
				accesscontrol.ActionAlertingNotificationsRead: nil,
			},
			existing:  allReceivers(),
			hasAccess: []models.Receiver{recv1, recv3},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			sut := createReceiverServiceSut(t, &secretsService)

			versions := map[string]string{}
			for _, recv := range tc.existing {
				created, err := sut.CreateReceiver(t.Context(), &recv, orgId, admin)
				require.NoError(t, err)
				versions[recv.UID] = created.Version
			}

			usr := &user.SignedInUser{OrgID: orgId, Permissions: map[int64]map[string][]string{
				orgId: tc.permissions,
			}}

			hasAccess := func(uid string) bool {
				for _, recv := range tc.hasAccess {
					if recv.UID == uid {
						return true
					}
				}
				return false
			}
			for _, recv := range allReceivers() {
				err := sut.DeleteReceiver(t.Context(), recv.UID, models.ProvenanceNone, versions[recv.UID], orgId, usr)
				if hasAccess(recv.UID) {
					require.NoErrorf(t, err, "should have access to receiver '%s', but doesn't", recv.Name)
				} else {
					assert.ErrorIsf(t, err, ac.ErrAuthorizationBase, "should not have access to receiver '%s', but does", recv.Name)
				}
			}
		})
	}
}

func TestReceiverService_InUseMetadata(t *testing.T) {
	secretsService := fake_secrets.NewFakeSecretsService()

	admin := &user.SignedInUser{OrgID: 1, OrgRole: org.RoleAdmin, Permissions: map[int64]map[string][]string{
		1: {
			accesscontrol.ActionAlertingNotificationsWrite: nil,
			accesscontrol.ActionAlertingNotificationsRead:  nil,
		},
	}}

	for _, tc := range []struct {
		name             string
		user             identity.Requester
		storeRoute       v1.Route
		storeSettings    map[models.AlertRuleKey]models.ContactPointRouting
		existing         []*models.Receiver
		expectedMetadata map[string]models.ReceiverMetadata
	}{
		{
			name: "mixed metadata",
			user: admin,
			existing: []*models.Receiver{
				new(models.ReceiverGen(models.ReceiverMuts.WithUID("receiver1-uid"), models.ReceiverMuts.WithName("receiver1"))()),
				new(models.ReceiverGen(models.ReceiverMuts.WithUID("receiver2-uid"), models.ReceiverMuts.WithName("receiver2"))()),
				new(models.ReceiverGen(models.ReceiverMuts.WithUID("receiver3-uid"), models.ReceiverMuts.WithName("receiver3"))()),
				new(models.ReceiverGen(models.ReceiverMuts.WithUID("receiver4-uid"), models.ReceiverMuts.WithName("receiver4"))()),
			},
			storeSettings: map[models.AlertRuleKey]models.ContactPointRouting{
				{OrgID: 1, UID: "rule1uid"}: models.ContactPointRoutingGen(models.CPRMuts.WithReceiver("receiver1"))(),
				{OrgID: 1, UID: "rule2uid"}: models.ContactPointRoutingGen(models.CPRMuts.WithReceiver("receiver2"))(),
			},
			storeRoute: v1.Route{
				Receiver: "receiver1",
				Routes: []*v1.Route{
					{Receiver: "receiver2"},
					{Receiver: "receiver3"},
					{
						Receiver: "receiver4",
						Routes: []*v1.Route{
							{Receiver: "receiver1"},
							{Receiver: "receiver3"},
						},
					},
				},
			},
			expectedMetadata: map[string]models.ReceiverMetadata{
				"receiver1-uid": {
					InUseByRules:  []models.AlertRuleKey{{OrgID: 1, UID: "rule1uid"}},
					InUseByRoutes: 2,
					CanUse:        true,
				},
				"receiver2-uid": {
					InUseByRules:  []models.AlertRuleKey{{OrgID: 1, UID: "rule2uid"}},
					InUseByRoutes: 1,
					CanUse:        true,
				},
				"receiver3-uid": {
					InUseByRules:  []models.AlertRuleKey{},
					InUseByRoutes: 2,
					CanUse:        true,
				},
				"receiver4-uid": {
					InUseByRules:  []models.AlertRuleKey{},
					InUseByRoutes: 1,
					CanUse:        true,
				},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeAlertRuleNotificationStore{}
			store.ListContactPointRoutingsFn = func(ctx context.Context, q models.ListContactPointRoutingsQuery) (map[models.AlertRuleKey]models.ContactPointRouting, error) {
				return tc.storeSettings, nil
			}

			sut := createReceiverServiceSut(t, &secretsService)
			sut.ruleNotificationsStore = store

			for _, recv := range tc.existing {
				_, err := sut.CreateReceiver(t.Context(), recv, tc.user.GetOrgID(), tc.user)
				require.NoError(t, err)
			}

			// Create route after receivers as they will be referenced.
			revision, err := sut.cfgStore.Get(t.Context(), tc.user.GetOrgID())
			require.NoError(t, err)
			revision.Config.AlertmanagerConfig.Route = &tc.storeRoute
			err = sut.cfgStore.Save(t.Context(), revision, tc.user.GetOrgID())
			require.NoError(t, err)

			metadata, err := sut.InUseMetadata(t.Context(), tc.user.GetOrgID(), tc.existing...)
			require.NoError(t, err)

			assert.Lenf(t, metadata, len(tc.expectedMetadata), "unexpected metadata length")
			for _, recv := range tc.existing {
				expected, ok := tc.expectedMetadata[recv.UID]
				assert.Truef(t, ok, "missing metadata for receiver uid: %q, name: %q", recv.UID, recv.Name)
				assert.ElementsMatch(t, expected.InUseByRules, metadata[recv.UID].InUseByRules, "unexpected rules metadata for receiver uid: %q, name: %q", recv.UID, recv.Name)
				assert.Equalf(t, expected.InUseByRoutes, metadata[recv.UID].InUseByRoutes, "unexpected routes metadata for receiver uid: %q, name: %q", recv.UID, recv.Name)
			}
		})
	}
}

func TestReceiverService_AccessControlMetadata(t *testing.T) {
	secretsService := fake_secrets.NewFakeSecretsService()
	sut := createReceiverServiceSut(t, &secretsService, withImportedIncluded)

	admin := &user.SignedInUser{OrgID: 1, OrgRole: org.RoleAdmin, Permissions: map[int64]map[string][]string{
		1: {
			accesscontrol.ActionAlertingNotificationsWrite: nil,
			accesscontrol.ActionAlertingNotificationsRead:  nil,
			accesscontrol.ActionAlertingReceiversReadSecrets: []string{
				models.ScopeReceiversProvider.GetResourceAllScope(),
			},
		},
	}}

	r, err := sut.GetReceiver(t.Context(), string(v1.ReceiverUID("receiver1")), false, admin)
	require.NoError(t, err)

	t.Run("should override metadata for imported receivers", func(t *testing.T) {
		meta, err := sut.AccessControlMetadata(t.Context(), admin, r)
		require.NoError(t, err)
		expectedPermissions := models.NewReceiverPermissionSet()
		expectedPermissions.Set(models.ReceiverPermissionAdmin, false)
		expectedPermissions.Set(models.ReceiverPermissionWrite, false)
		expectedPermissions.Set(models.ReceiverPermissionDelete, false)
		expectedPermissions.Set(models.ReceiverPermissionModifyProtected, false)
		expectedPermissions.Set(models.ReceiverPermissionTest, false)
		expectedPermissions.Set(models.ReceiverPermissionReadSecret, true)

		expected := map[string]models.ReceiverPermissionSet{
			r.GetUID(): expectedPermissions,
		}
		assert.Equal(t, expected, meta)
	})
}

type createReceiverServiceSutOpt func(*testing.T, *ReceiverService)

func withInvalidExtraConfig(t *testing.T, sut *ReceiverService) {
	t.Helper()
	extra := getExtraConfig()
	extra.AlertmanagerConfig = "yaml:invalid"
	cfg := createEncryptedConfig(t, sut.encryptionService, extra)
	store := fakes.NewFakeAlertmanagerConfigStore(cfg)
	sut.cfgStore = legacy_storage.NewAlertmanagerConfigStore(store, NewExtraConfigsCrypto(sut.encryptionService), featuremgmt.WithFeatures())
}

func withImportedIncluded(_ *testing.T, sut *ReceiverService) {
	sut.includeImported = true
}

func withAllowedIntegrations(types ...schema.IntegrationType) createReceiverServiceSutOpt {
	allowed := make(map[schema.IntegrationType]struct{}, len(types))
	for _, t := range types {
		allowed[t] = struct{}{}
	}
	return func(_ *testing.T, sut *ReceiverService) {
		sut.allowedIntegrations = allowed
	}
}

func withEmailValidator(emailValidator EmailIntegrationValidator) createReceiverServiceSutOpt {
	return func(_ *testing.T, sut *ReceiverService) {
		sut.emailValidator = emailValidator
	}
}

// fakeAMStatusFetcher is a test double for amReceiverStatusFetcher.
type fakeAMStatusFetcher struct {
	statuses []alertingModels.ReceiverStatus
	err      error
}

func (f *fakeAMStatusFetcher) GetReceiverStatuses(_ context.Context, _ int64) ([]alertingModels.ReceiverStatus, error) {
	return f.statuses, f.err
}

func withAMReceiverStatuses(statuses ...alertingModels.ReceiverStatus) createReceiverServiceSutOpt {
	return func(_ *testing.T, sut *ReceiverService) {
		sut.amStatusFetcher = &fakeAMStatusFetcher{statuses: statuses}
	}
}

func TestReceiverService_Manager(t *testing.T) {
	secretsService := fake_secrets.NewFakeSecretsService()
	writer := &user.SignedInUser{OrgID: 1, Permissions: map[int64]map[string][]string{
		1: {
			accesscontrol.ActionAlertingNotificationsWrite: nil,
			accesscontrol.ActionAlertingNotificationsRead:  nil,
		},
	}}
	terraform := utils.ManagerProperties{Kind: utils.ManagerKindTerraform, Identity: "tf-id"}

	sut := createReceiverServiceSut(t, secretsService)
	// The fake store only keeps provenance, so record the managers it is given.
	stored := map[string]utils.ManagerProperties{}
	provStore := sut.provisioningStore.(*fakes.FakeProvisioningStore)
	provStore.SetManagerPropertiesFunc = func(_ context.Context, o models.Provisionable, _ int64, m utils.ManagerProperties) error {
		stored[o.ResourceID()] = m
		return nil
	}
	provStore.GetAllManagerPropertiesFunc = func(_ context.Context, _ int64, _ string) (map[string]utils.ManagerProperties, error) {
		return stored, nil
	}

	slack := models.IntegrationGen(models.IntegrationMuts.WithName("managed"), models.IntegrationMuts.WithValidConfig("slack"))()
	email := models.IntegrationGen(models.IntegrationMuts.WithName("managed"), models.IntegrationMuts.WithValidConfig("email"))()
	receiver := models.ReceiverGen(models.ReceiverMuts.WithName("managed"), models.ReceiverMuts.WithIntegrations(slack, email))()
	receiver.Manager = terraform

	created, err := sut.CreateReceiver(t.Context(), &receiver, writer.GetOrgID(), writer)
	require.NoError(t, err)
	assert.Equal(t, terraform, created.Manager)
	assert.Equal(t, models.ProvenanceAPI, created.Provenance())
	// The manager is persisted on every integration.
	assert.Equal(t, map[string]utils.ManagerProperties{slack.UID: terraform, email.UID: terraform}, stored)

	got, err := sut.GetReceiver(t.Context(), created.UID, false, writer)
	require.NoError(t, err)
	assert.Equal(t, terraform, got.Manager)
	assert.Equal(t, models.ProvenanceAPI, got.Provenance())

	list, err := sut.GetReceivers(t.Context(), models.GetReceiversQuery{OrgID: writer.GetOrgID(), Names: []string{"managed"}}, writer)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, terraform, list[0].Manager)
}

func TestReceiverService_ProvisionedIntegrationGatesReceiver(t *testing.T) {
	writer := &user.SignedInUser{OrgID: 1, Permissions: map[int64]map[string][]string{
		1: {
			accesscontrol.ActionAlertingNotificationsWrite: nil,
			accesscontrol.ActionAlertingNotificationsRead:  nil,
		},
	}}
	plugin := utils.ManagerProperties{Kind: utils.ManagerKindPlugin, Identity: "my-plugin"}

	for _, provisioned := range []utils.ManagerProperties{
		models.ProvenanceToManagerProperties(models.ProvenanceFile),
		{Kind: utils.ManagerKindFileProvisioning, Identity: "bootstrap"},
	} {
		t.Run(string(provisioned.Kind), func(t *testing.T) {
			sut := createReceiverServiceSut(t, fake_secrets.NewFakeSecretsService())
			stored := map[string]utils.ManagerProperties{}
			provStore := sut.provisioningStore.(*fakes.FakeProvisioningStore)
			provStore.SetManagerPropertiesFunc = func(_ context.Context, o models.Provisionable, _ int64, m utils.ManagerProperties) error {
				stored[o.ResourceID()] = m
				return nil
			}
			provStore.GetAllManagerPropertiesFunc = func(_ context.Context, _ int64, _ string) (map[string]utils.ManagerProperties, error) {
				return stored, nil
			}

			slack := models.IntegrationGen(models.IntegrationMuts.WithName("mixed"), models.IntegrationMuts.WithValidConfig("slack"))()
			email := models.IntegrationGen(models.IntegrationMuts.WithName("mixed"), models.IntegrationMuts.WithValidConfig("email"))()
			receiver := models.ReceiverGen(models.ReceiverMuts.WithName("mixed"), models.ReceiverMuts.WithIntegrations(slack, email))()
			receiver.Manager = plugin
			created, err := sut.CreateReceiver(t.Context(), &receiver, writer.GetOrgID(), writer)
			require.NoError(t, err)

			// File provisioning takes over the second integration of the plugin-managed receiver.
			stored[email.UID] = provisioned

			got, err := sut.GetReceiver(t.Context(), created.UID, false, writer)
			require.NoError(t, err)
			assert.Equal(t, provisioned, got.Manager)
			assert.Equal(t, models.ProvenanceFile, got.Provenance())

			// An update that keeps the plugin manager would drop the provisioning of the second integration.
			update := got.Clone()
			update.Manager = plugin
			_, err = sut.UpdateReceiver(t.Context(), &update, nil, writer.GetOrgID(), writer)
			require.ErrorIs(t, err, validation.ErrProvenanceChangeNotAllowed.Base)
			assert.Equal(t, map[string]utils.ManagerProperties{slack.UID: plugin, email.UID: provisioned}, stored)
		})
	}
}

func createReceiverServiceSut(t *testing.T, encryptSvc secretService, opts ...createReceiverServiceSutOpt) *ReceiverService {
	cfg := createEncryptedConfig(t, encryptSvc, getExtraConfig())
	store := fakes.NewFakeAlertmanagerConfigStore(cfg)
	xact := newNopTransactionManager()
	provisioningStore := fakes.NewFakeProvisioningStore()

	sut := NewReceiverService(
		ac.NewReceiverAccess[*models.Receiver](acimpl.ProvideAccessControl(featuremgmt.WithFeatures()), false),
		legacy_storage.NewAlertmanagerConfigStore(store, NewExtraConfigsCrypto(encryptSvc), featuremgmt.WithFeatures()),
		provisioningStore,
		&fakeAlertRuleNotificationStore{},
		routes.NewFakeService(legacy_storage.ConfigRevision{}),
		encryptSvc,
		xact,
		log.NewNopLogger(),
		fakes.NewFakeReceiverPermissionsService(),
		tracing.InitializeTracerForTest(),
		validation.ValidateProvenanceRelaxed,
		false,
		nil,
		&NoopOrgEmailValidator{},
		&fakeAMStatusFetcher{},
	)
	for _, opt := range opts {
		opt(t, sut)
	}
	return sut
}

func createEncryptedConfig(t *testing.T, secretService secretService, extraConfig *v1.ExtraConfiguration) string {
	c, err := Load([]byte(defaultAlertmanagerConfigJSON))
	require.NoError(t, err)
	err = EncryptReceiverConfigs(c.GetReceivers(), func(ctx context.Context, payload []byte) ([]byte, error) {
		return secretService.Encrypt(ctx, payload, secrets.WithoutScope())
	})
	require.NoError(t, err)
	if extraConfig != nil {
		c.ExtraConfigs = append(c.ExtraConfigs, *extraConfig)
		require.NoError(t, NewExtraConfigsCrypto(secretService).EncryptExtraConfigs(t.Context(), c))
	}
	bytes, err := legacy_storage.SerializeAlertmanagerConfig(*c)
	require.NoError(t, err)
	return string(bytes)
}

func multiQ(orgID int64, names ...string) models.GetReceiversQuery {
	return models.GetReceiversQuery{
		OrgID: orgID,
		Names: names,
	}
}

const defaultAlertmanagerConfigJSON = `
{
	"template_files": null,
	"alertmanager_config": {
		"route": {
			"receiver": "grafana-default-email",
			"group_by": [
				"..."
			],
			"routes": [{
				"receiver": "grafana-default-email",
				"object_matchers": [["a", "=", "b"]]
			}]
		},
		"templates": null,
		"receivers": [{
			"name": "grafana-default-email",
			"grafana_managed_receiver_configs": [{
				"uid": "UID1",
				"name": "grafana-default-email",
				"type": "email",
				"disableResolveMessage": false,
				"settings": {
					"addresses": "\u003cexample@example.com\u003e"
				},
				"secureFields": {}
			}]
		}, {
			"name": "slack receiver",
			"grafana_managed_receiver_configs": [{
				"uid": "UID2",
				"name": "slack receiver",
				"type": "slack",
				"disableResolveMessage": false,
				"settings": {},
				"secureSettings": {"url":"secure url"}
			}]
		}]
	}
}
`

func getExtraConfig() *v1.ExtraConfiguration {
	return &v1.ExtraConfiguration{
		Identifier:         "import",
		TemplateFiles:      nil,
		AlertmanagerConfig: defaultExtraConfig,
	}
}

const defaultExtraConfig = `
route:
  receiver: receiver1
  routes:
    - receiver: email-receiver
receivers:
  - name: empty receiver
  - name: receiver1
    webhook_configs:
      - url: 'https://webhook.example.com/alerts'
        http_config:
          basic_auth:
            username: 'admin'
            password: 'super-secret-password'
      - url: 'https://slack.com/webhook/ABC123'
        send_resolved: true
  - name: email-receiver
    email_configs:
      - to: 'alerts@example.com'
        from: 'grafana@example.com'
        smarthost: 'smtp.gmail.com:587'
        auth_username: 'grafana@example.com'
        auth_password: 'another-secret-password'
`

type NopTransactionManager struct{}

func newNopTransactionManager() *NopTransactionManager {
	return &NopTransactionManager{}
}

func (n *NopTransactionManager) InTransaction(ctx context.Context, work func(ctx context.Context) error) error {
	return work(context.WithValue(ctx, NopTransactionManager{}, struct{}{}))
}

func assertInTransaction(t *testing.T, ctx context.Context) {
	assert.Truef(t, ctx.Value(NopTransactionManager{}) != nil, "Expected to be executed in transaction but there is none")
}

func receiverFingerprintCompat(t *testing.T, r *models.Receiver) string {
	// Some test versions are computed via the domain-level Fingerprint() (see models.CopyReceiverWith/ReceiverGen).
	// This is a different formula than v1.ReceiverFingerprint that is no longer used by the real
	// UpdateReceiver path.
	// This is only needed in the interim while both models.Receiver and v1.PostableApiReceiver both exist.
	postable, err := legacy_storage.ReceiverToPostableApiReceiver(r)
	require.NoError(t, err)
	return v1.ReceiverFingerprint(postable)
}
