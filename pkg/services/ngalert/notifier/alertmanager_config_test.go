package notifier

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/merge"
	"github.com/grafana/grafana/pkg/services/ngalert/remote/client"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
)

// noopExtraConfigAuthz permits all alertmanager import operations — for use in tests
// that exercise config logic rather than authorization.
type noopExtraConfigAuthz struct{}

func (noopExtraConfigAuthz) AuthorizeCreate(_ context.Context, _ identity.Requester) error {
	return nil
}
func (noopExtraConfigAuthz) AuthorizeUpdate(_ context.Context, _ identity.Requester, _ string) error {
	return nil
}
func (noopExtraConfigAuthz) AuthorizeDelete(_ context.Context, _ identity.Requester, _ string) error {
	return nil
}
func (noopExtraConfigAuthz) AuthorizePromote(_ context.Context, _ identity.Requester, _ merge.MergeResult) error {
	return nil
}

type stubExtraConfigAuthz struct {
	createErr  error
	updateErr  error
	deleteErr  error
	promoteErr error
}

func (s stubExtraConfigAuthz) AuthorizeCreate(_ context.Context, _ identity.Requester) error {
	return s.createErr
}
func (s stubExtraConfigAuthz) AuthorizeUpdate(_ context.Context, _ identity.Requester, _ string) error {
	return s.updateErr
}
func (s stubExtraConfigAuthz) AuthorizeDelete(_ context.Context, _ identity.Requester, _ string) error {
	return s.deleteErr
}
func (s stubExtraConfigAuthz) AuthorizePromote(_ context.Context, _ identity.Requester, _ merge.MergeResult) error {
	return s.promoteErr
}

func TestMultiOrgAlertmanager_SaveAndApplyExtraConfiguration(t *testing.T) {
	orgID := int64(1)

	t.Run("fails when organization does not exist", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		extraConfig := v1.ExtraConfiguration{
			Identifier: "test-config",
			AlertmanagerConfig: `route:
  receiver: test-receiver`,
		}

		_, err := mam.SaveAndApplyExtraConfiguration(ctx, 999, &user.SignedInUser{}, noopExtraConfigAuthz{}, extraConfig, false, false, false)
		require.Error(t, err)
		require.ErrorContains(t, err, "failed to get current configuration")
	})

	t.Run("save new extra configuration", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		extraConfig := v1.ExtraConfiguration{
			Identifier:    "test-alertmanager-config",
			TemplateFiles: map[string]string{"test.tmpl": "{{ define \"test\" }}Test{{ end }}"},
			AlertmanagerConfig: `route:
  receiver: test-receiver
receivers:
  - name: test-receiver`,
		}

		renamed, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, extraConfig, false, false, false)
		require.NoError(t, err)
		require.Empty(t, renamed.Receivers, "no renaming should occur")
		require.Empty(t, renamed.TimeIntervals, "no renaming should occur")

		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettableConfig.ExtraConfigs, 1)
		require.Equal(t, extraConfig.Identifier, gettableConfig.ExtraConfigs[0].Identifier)
		require.Equal(t, extraConfig.TemplateFiles, gettableConfig.ExtraConfigs[0].TemplateFiles)

		// Test that we can get the alertmanager config from raw storage
		// We need to pass a decrypt function since the config is now encrypted
		stored := v1.ExtraConfiguration{
			Identifier:         gettableConfig.ExtraConfigs[0].Identifier,
			TemplateFiles:      gettableConfig.ExtraConfigs[0].TemplateFiles,
			AlertmanagerConfig: gettableConfig.ExtraConfigs[0].AlertmanagerConfig,
		}
		amConfig, err := stored.GetAlertmanagerConfig()
		require.NoError(t, err)
		require.Equal(t, "test-receiver", amConfig.Route.Receiver)
		require.Len(t, amConfig.Receivers, 1)
		require.Equal(t, "test-receiver", amConfig.Receivers[0].Name)
	})

	t.Run("dry run validates configuration without saving", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		extraConfig := v1.ExtraConfiguration{
			Identifier:    "dry-run-config",
			TemplateFiles: map[string]string{"test.tmpl": "{{ define \"test\" }}Test{{ end }}"},
			AlertmanagerConfig: `route:
  receiver: test-receiver
receivers:
  - name: test-receiver`,
		}

		// Call with dryRun=true
		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, extraConfig, false, true, false)
		require.NoError(t, err)

		// Verify configuration was NOT saved
		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettableConfig.ExtraConfigs, 0, "configuration should not be saved in dry run mode")
	})

	t.Run("replace existing extra configuration with same identifier", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		identifier := "test-config"

		// First add a configuration
		originalConfig := v1.ExtraConfiguration{
			Identifier: identifier,
			AlertmanagerConfig: `route:
  receiver: original-receiver
receivers:
  - name: original-receiver`,
		}

		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, originalConfig, false, false, false)
		require.NoError(t, err)

		// Now replace it
		updatedConfig := v1.ExtraConfiguration{
			Identifier:    identifier,
			TemplateFiles: map[string]string{"updated.tmpl": "{{ define \"updated\" }}Updated{{ end }}"},
			AlertmanagerConfig: `route:
  receiver: updated-receiver
receivers:
  - name: updated-receiver`,
		}

		_, err = mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, updatedConfig, false, false, false)
		require.NoError(t, err)

		// Verify only one config exists with updated content
		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettableConfig.ExtraConfigs, 1)
		require.Equal(t, identifier, gettableConfig.ExtraConfigs[0].Identifier)
		require.Contains(t, gettableConfig.ExtraConfigs[0].TemplateFiles, "updated.tmpl")
	})

	t.Run("fail to create multiple extra configurations", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		firstConfig := v1.ExtraConfiguration{
			Identifier: "first-config",
			AlertmanagerConfig: `{
				"route": {
					"receiver": "first-receiver"
				},
				"receivers": [
					{
						"name": "first-receiver"
					}
				]
			}`,
		}

		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, firstConfig, false, false, false)
		require.NoError(t, err)

		secondConfig := v1.ExtraConfiguration{
			Identifier: "second-config",
			AlertmanagerConfig: `{
				"route": {
					"receiver": "second-receiver"
				},
				"receivers": [
					{
						"name": "second-receiver"
					}
				]
			}`,
		}

		_, err = mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, secondConfig, false, false, false)
		require.Error(t, err)
		require.ErrorContains(t, err, "multiple extra configurations are not supported")
		require.ErrorContains(t, err, "first-config")

		t.Run("replaces if replace=true", func(t *testing.T) {
			_, err = mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, secondConfig, true, false, false)
			require.NoError(t, err)

			gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
			require.NoError(t, err)
			require.Len(t, gettableConfig.ExtraConfigs, 1)
			require.Equal(t, secondConfig.Identifier, gettableConfig.ExtraConfigs[0].Identifier)
		})
	})

	t.Run("promote merges extra config into main config", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		identifier := "promoted-config"
		extraConfig := v1.ExtraConfiguration{
			Identifier:    identifier,
			TemplateFiles: map[string]string{"promoted.tmpl": `{{ define "promoted" }}Promoted{{ end }}`},
			AlertmanagerConfig: `route:
  receiver: promoted-receiver
receivers:
  - name: promoted-receiver`,
		}

		result, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, extraConfig, false, false, true)
		require.NoError(t, err)
		require.Equal(t, identifier, result.AddedRoute)
		require.Contains(t, result.AddedReceivers, "promoted-receiver")
		require.Len(t, result.AddedTemplates, 1, "one template UID should be reported as added")

		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		// Promoted config is merged into main config, so ExtraConfigs should be empty.
		require.Empty(t, gettableConfig.ExtraConfigs)
		// The promoted receiver should appear in the main alertmanager config.
		receiverNames := make([]string, 0, len(gettableConfig.AlertmanagerConfig.Receivers))
		for _, r := range gettableConfig.AlertmanagerConfig.Receivers {
			receiverNames = append(receiverNames, r.Name)
		}
		require.Contains(t, receiverNames, "promoted-receiver")

		// Promoted resources must not be provisioned (ProvenanceNone), so they remain editable.
		rawCfg, err := mam.configStore.GetLatestAlertmanagerConfiguration(ctx, orgID)
		require.NoError(t, err)
		cfg, err := Load([]byte(rawCfg.AlertmanagerConfiguration))
		require.NoError(t, err)
		for _, tmpl := range cfg.Templates {
			if tmpl.Title == "promoted.tmpl" {
				require.Equal(t, models.ProvenanceNone, tmpl.Provenance,
					"promoted template must have ProvenanceNone, not provisioned")
				return
			}
		}
		t.Fatal("promoted.tmpl not found in raw config templates")
	})

	t.Run("non-promoted extra config templates are provisioned", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		extraConfig := v1.ExtraConfiguration{
			Identifier:    "imported-config",
			TemplateFiles: map[string]string{"imported.tmpl": `{{ define "imported" }}Imported{{ end }}`},
			AlertmanagerConfig: `route:
  receiver: imported-receiver
receivers:
  - name: imported-receiver`,
		}

		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, extraConfig, false, false, false)
		require.NoError(t, err)

		// Non-promoted templates stay in ExtraConfigs and are not merged into cfg.Templates.
		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettableConfig.ExtraConfigs, 1)

		// The merged (runtime) config still carries the template with ConvertedPrometheus provenance.
		rawCfg, err := mam.configStore.GetLatestAlertmanagerConfiguration(ctx, orgID)
		require.NoError(t, err)
		cfg, err := Load([]byte(rawCfg.AlertmanagerConfiguration))
		require.NoError(t, err)
		// Raw config should have no templates at the top level — they live in ExtraConfigs.
		for _, tmpl := range cfg.Templates {
			require.NotEqual(t, "imported.tmpl", tmpl.Title, "non-promoted template must not appear in top-level Templates")
		}
	})

	t.Run("fail to create extra configuration with identifier that used in managed routes", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		identifier := "test-config"

		cfg := v1.AMConfigV1{
			ManagedRoutes: map[string]*v1.Route{
				identifier: {Receiver: "initial-receiver"},
			},
			AlertmanagerConfig: v1.PostableApiAlertingConfig{
				Config: v1.Config{
					Route: &v1.Route{
						Receiver: "initial-receiver",
					},
				},
			},
			Receivers: v1.ReceiversFromSlice([]*v1.PostableApiReceiver{
				{
					Name: "initial-receiver",
				},
			}),
		}

		cfgToSave, err := legacy_storage.SerializeAlertmanagerConfig(cfg)
		require.NoError(t, err)

		err = mam.configStore.SaveAlertmanagerConfiguration(ctx, &models.SaveAlertmanagerConfigurationCmd{
			AlertmanagerConfiguration: string(cfgToSave),
			Default:                   false,
			ConfigurationVersion:      fmt.Sprintf("v%d", models.AlertConfigurationVersion),
			OrgID:                     orgID,
			LastApplied:               time.Now().UTC().Unix(),
		})
		require.NoError(t, err)

		originalConfig := v1.ExtraConfiguration{
			Identifier: identifier,
			AlertmanagerConfig: `route:
  receiver: original-receiver
receivers:
  - name: original-receiver`,
		}

		_, err = mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, originalConfig, false, false, false)
		require.ErrorIs(t, err, ErrIdentifierAlreadyExists)
	})

	for _, identifier := range []string{
		models.DefaultRoutingTreeName,
		models.DefaultRoutingTreeNameAlias,
	} {
		t.Run("fail to create extra configuration with reserved identifier "+identifier, func(t *testing.T) {
			mam := setupMam(t, nil)
			ctx := t.Context()
			require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

			extraConfig := v1.ExtraConfiguration{
				Identifier: identifier,
				AlertmanagerConfig: `route:
  receiver: original-receiver
receivers:
  - name: original-receiver`,
			}

			_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, extraConfig, false, false, false)
			require.ErrorIs(t, err, ErrIdentifierAlreadyExists.Base)
			require.ErrorContains(t, err, identifier)
		})
	}
}

func TestMultiOrgAlertmanager_DeleteExtraConfiguration(t *testing.T) {
	orgID := int64(1)

	t.Run("successfully delete existing extra configuration", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		identifier := "test-identifier"

		extraConfig := v1.ExtraConfiguration{
			Identifier: identifier,
			AlertmanagerConfig: `route:
  receiver: test-receiver
receivers:
  - name: test-receiver`,
		}

		renamed, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, extraConfig, false, false, false)
		require.NoError(t, err)
		require.Empty(t, renamed.Receivers, "no renaming should occur")
		require.Empty(t, renamed.TimeIntervals, "no renaming should occur")

		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettableConfig.ExtraConfigs, 1)

		err = mam.DeleteExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, identifier)
		require.NoError(t, err)

		gettableConfig, err = mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettableConfig.ExtraConfigs, 0)
	})

	t.Run("deletion of non-existent configuration", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		err := mam.DeleteExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, "non-existent")
		require.NoError(t, err)
	})

	t.Run("deletion in non-existent org fails", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()

		err := mam.DeleteExtraConfiguration(ctx, 999, &user.SignedInUser{}, noopExtraConfigAuthz{}, "test-config")
		require.Error(t, err)
		require.ErrorContains(t, err, "failed to get current configuration")
	})
}

func TestMultiOrgAlertmanager_ExtraConfigurationAuthz(t *testing.T) {
	orgID := int64(1)
	ctx := t.Context()

	validConfig := v1.ExtraConfiguration{
		Identifier: "config-a",
		AlertmanagerConfig: `route:
  receiver: test-receiver
receivers:
  - name: test-receiver`,
	}

	t.Run("SaveAndApply: AuthorizeCreate denied", func(t *testing.T) {
		mam := setupMam(t, nil)
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		authz := stubExtraConfigAuthz{createErr: errors.New("forbidden")}
		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, authz, validConfig, false, false, false)
		require.Error(t, err)

		// Verify no config was saved.
		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettableConfig.ExtraConfigs, 0)
	})

	t.Run("SaveAndApply: AuthorizeUpdate denied", func(t *testing.T) {
		mam := setupMam(t, nil)
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		// Save the config first with noop authz.
		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, validConfig, false, false, false)
		require.NoError(t, err)

		// Try updating with update denied.
		authz := stubExtraConfigAuthz{updateErr: errors.New("forbidden")}
		_, err = mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, authz, validConfig, false, false, false)
		require.Error(t, err)
	})

	t.Run("SaveAndApply replace=true: AuthorizeDelete denied for displaced config", func(t *testing.T) {
		mam := setupMam(t, nil)
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		// Save config A first.
		configA := v1.ExtraConfiguration{
			Identifier: "config-a",
			AlertmanagerConfig: `route:
  receiver: test-receiver
receivers:
  - name: test-receiver`,
		}
		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, configA, false, false, false)
		require.NoError(t, err)

		// Try to save config B with replace=true, but delete is denied.
		configB := v1.ExtraConfiguration{
			Identifier: "config-b",
			AlertmanagerConfig: `route:
  receiver: test-receiver
receivers:
  - name: test-receiver`,
		}
		authz := stubExtraConfigAuthz{deleteErr: errors.New("forbidden")}
		_, err = mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, authz, configB, true, false, false)
		require.Error(t, err)
	})

	t.Run("SaveAndApply promote=true: AuthorizePromote denied", func(t *testing.T) {
		mam := setupMam(t, nil)
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		authz := stubExtraConfigAuthz{promoteErr: errors.New("forbidden")}
		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, authz, validConfig, false, false, true)
		require.Error(t, err)

		// Verify no config was saved.
		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettableConfig.ExtraConfigs, 0)
	})

	t.Run("Delete: AuthorizeDelete denied", func(t *testing.T) {
		mam := setupMam(t, nil)
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		// Save config first.
		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, validConfig, false, false, false)
		require.NoError(t, err)

		// Try to delete with delete denied.
		authz := stubExtraConfigAuthz{deleteErr: errors.New("forbidden")}
		err = mam.DeleteExtraConfiguration(ctx, orgID, &user.SignedInUser{}, authz, validConfig.Identifier)
		require.Error(t, err)

		// Verify config still exists.
		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettableConfig.ExtraConfigs, 1)
	})
}

func TestMultiOrgAlertmanager_PromoteExtraConfiguration(t *testing.T) {
	orgID := int64(1)
	ctx := t.Context()

	extraConfig := v1.ExtraConfiguration{
		Identifier: "my-import",
		AlertmanagerConfig: `route:
  receiver: imported-receiver
receivers:
  - name: imported-receiver`,
	}

	t.Run("promotes staged config into main config", func(t *testing.T) {
		mam := setupMam(t, nil)
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, extraConfig, false, false, false)
		require.NoError(t, err)

		renamed, err := mam.PromoteExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, extraConfig.Identifier)
		require.NoError(t, err)
		require.Empty(t, renamed.Receivers, "no renames expected")
		require.Empty(t, renamed.TimeIntervals, "no renames expected")

		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)

		// ExtraConfigs must be empty after promotion.
		require.Empty(t, gettableConfig.ExtraConfigs, "extra config must be removed after promotion")

		// Imported receiver must now be in the main config.
		receiverNames := make([]string, 0, len(gettableConfig.AlertmanagerConfig.Receivers))
		for _, r := range gettableConfig.AlertmanagerConfig.Receivers {
			receiverNames = append(receiverNames, r.Name)
		}
		require.Contains(t, receiverNames, "imported-receiver")
	})

	t.Run("rejects staged config with unknown fields and keeps it staged", func(t *testing.T) {
		mam := setupMam(t, nil)
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		legacy := v1.ExtraConfiguration{
			Identifier: "legacy-import",
			AlertmanagerConfig: `route:
  receiver: imported-receiver
receivers:
  - name: imported-receiver
    foo_configs: [{}]`,
		}
		// Saving stays lenient; only new submissions are validated strictly.
		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, legacy, false, false, false)
		require.NoError(t, err)

		_, err = mam.PromoteExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, legacy.Identifier)
		require.ErrorContains(t, err, "foo_configs")

		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettableConfig.ExtraConfigs, 1, "config must stay staged")
	})

	t.Run("returns not-found error when identifier does not exist", func(t *testing.T) {
		mam := setupMam(t, nil)
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		_, err := mam.PromoteExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, "nonexistent")
		require.Error(t, err)
		require.ErrorIs(t, err, ErrAlertmanagerExtraConfigNotFound)
	})

	t.Run("returns error when org does not exist", func(t *testing.T) {
		mam := setupMam(t, nil)

		_, err := mam.PromoteExtraConfiguration(ctx, 999, &user.SignedInUser{}, noopExtraConfigAuthz{}, extraConfig.Identifier)
		require.ErrorContains(t, err, "failed to get current configuration")
	})

	t.Run("renames receiver on name collision", func(t *testing.T) {
		mam := setupMam(t, nil)
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		// The default Grafana config already has a receiver named "grafana-default-email".
		// Import a config whose receiver collides with it.
		colliding := v1.ExtraConfiguration{
			Identifier: "importer",
			AlertmanagerConfig: `route:
  receiver: grafana-default-email
receivers:
  - name: grafana-default-email`,
		}

		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, colliding, false, false, false)
		require.NoError(t, err)

		renamed, err := mam.PromoteExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, "importer")
		require.NoError(t, err)
		require.NotEmpty(t, renamed.Receivers, "collision must produce a rename")
	})

	t.Run("promoted templates have no converted_prometheus provenance in config blob", func(t *testing.T) {
		mam := setupMam(t, nil)
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		withTemplate := v1.ExtraConfiguration{
			Identifier: "tmpl-import",
			AlertmanagerConfig: `route:
  receiver: tmpl-receiver
receivers:
  - name: tmpl-receiver`,
			TemplateFiles: map[string]string{
				"my-template": `{{ define "my-template" }}hello{{ end }}`,
			},
		}

		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, withTemplate, false, false, false)
		require.NoError(t, err)

		_, err = mam.PromoteExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, "tmpl-import")
		require.NoError(t, err)

		// Load the raw config and verify templates don't have converted_prometheus provenance.
		raw, err := mam.configStore.GetLatestAlertmanagerConfiguration(ctx, orgID)
		require.NoError(t, err)
		cfg, err := Load([]byte(raw.AlertmanagerConfiguration))
		require.NoError(t, err)
		for _, tmpl := range cfg.Templates {
			require.NotEqual(t, definitions.Provenance(models.ProvenanceConvertedPrometheus), tmpl.Provenance,
				"template %q must not have converted_prometheus provenance after promotion", tmpl.Title)
		}
	})
}

// withConfigClient gives the syncer a Config client without resources. Reads succeed and find
// nothing, like an org that never recorded an identifier.
func withConfigClient(mam *MultiOrgAlertmanager) *fakeConfigClient {
	c := newFakeConfigClient()
	mam.externalAMSyncer.clientGenerator = c
	mam.externalAMSyncer.namespaceMapper = c.nsMapper
	return c
}

func TestMultiOrgAlertmanager_ExtraConfigManagedBy(t *testing.T) {
	orgID := int64(1)

	newStagedConfig := func(identifier string) v1.ExtraConfiguration {
		return v1.ExtraConfiguration{
			Identifier: identifier,
			AlertmanagerConfig: `route:
  receiver: staged-receiver
receivers:
  - name: staged-receiver`,
		}
	}
	cfgWithSyncUID := func(t *testing.T, uid string) *setting.Cfg {
		return &setting.Cfg{
			DataPath: t.TempDir(),
			UnifiedAlerting: setting.UnifiedAlertingSettings{
				AlertmanagerConfigPollInterval: 3 * time.Minute,
				DefaultConfiguration:           defaultConfig,
				ExternalAlertmanagerUID:        uid,
			},
		}
	}
	enableSyncFlag := func(t *testing.T) {
		require.NoError(t, openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
			featuremgmt.FlagAlertingSyncExternalAlertmanager: {DefaultVariant: "on", Variants: map[string]any{"on": true}},
		})))
		t.Cleanup(func() { _ = openfeature.SetProvider(openfeature.NoopProvider{}) })
	}

	t.Run("no staged config", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Empty(t, gettableConfig.ExtraConfigs)
	})

	t.Run("manual import with no active sync is manual", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, newStagedConfig("manual-import"), false, false, false)
		require.NoError(t, err)

		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettableConfig.ExtraConfigs, 1)
		require.Equal(t, "manual", gettableConfig.ExtraConfigs[0].ManagedBy)
	})

	t.Run("resolution error degrades to manual and does not fail the read", func(t *testing.T) {
		// Flag on but setupMam's syncer has no clientGenerator, so resolution errors.
		enableSyncFlag(t)
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, newStagedConfig("manual-import"), false, false, false)
		require.NoError(t, err)

		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err, "a sync-resolution error must not fail the config read")
		require.Len(t, gettableConfig.ExtraConfigs, 1)
		require.Equal(t, "manual", gettableConfig.ExtraConfigs[0].ManagedBy)
	})

	asAutoSync := func(ec v1.ExtraConfiguration) v1.ExtraConfiguration {
		ec.ManagedBy = v1.ExtraConfigManagedByAutoSync
		return ec
	}

	t.Run("identifier matching the ini-configured sync datasource is auto-sync", func(t *testing.T) {
		enableSyncFlag(t)
		mam := setupMam(t, cfgWithSyncUID(t, "mimir-ds-uid"))
		withConfigClient(mam)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, asAutoSync(newStagedConfig("mimir-ds-uid")), false, false, false)
		require.NoError(t, err)

		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettableConfig.ExtraConfigs, 1)
		require.Equal(t, "auto-sync", gettableConfig.ExtraConfigs[0].ManagedBy)
	})

	t.Run("manual import staged alongside an unrelated active sync is still manual", func(t *testing.T) {
		enableSyncFlag(t)
		mam := setupMam(t, cfgWithSyncUID(t, "mimir-ds-uid"))
		withConfigClient(mam)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, newStagedConfig("manual-import"), false, false, false)
		require.NoError(t, err)

		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettableConfig.ExtraConfigs, 1)
		require.Equal(t, "manual", gettableConfig.ExtraConfigs[0].ManagedBy)
	})

	t.Run("matching identifier stays manual when the sync flag is off", func(t *testing.T) {
		// Regression: a leftover config from before a flag rollback must not read as
		// auto-sync-owned once the syncer has stopped touching it.
		mam := setupMam(t, cfgWithSyncUID(t, "mimir-ds-uid"))
		withConfigClient(mam)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, newStagedConfig("mimir-ds-uid"), false, false, false)
		require.NoError(t, err)

		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettableConfig.ExtraConfigs, 1)
		require.Equal(t, "manual", gettableConfig.ExtraConfigs[0].ManagedBy)
	})

	t.Run("nil externalAMSyncer defaults to manual without panicking", func(t *testing.T) {
		mam := &MultiOrgAlertmanager{logger: log.New("testlogger")}
		extraConfigs := []definitions.ExtraConfiguration{{Identifier: "whatever"}}

		require.NotPanics(t, func() {
			mam.setExtraConfigOrigin(t.Context(), orgID, extraConfigs)
		})
		require.Equal(t, "manual", extraConfigs[0].ManagedBy)
	})

	t.Run("manual stage using the sync datasource identifier is not mislabelled auto-sync", func(t *testing.T) {
		enableSyncFlag(t)
		mam := setupMam(t, cfgWithSyncUID(t, "mimir-ds-uid"))
		withConfigClient(mam)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, newStagedConfig("mimir-ds-uid"), false, false, false)
		require.NoError(t, err)

		gettableConfig, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettableConfig.ExtraConfigs, 1)
		require.Equal(t, "manual", gettableConfig.ExtraConfigs[0].ManagedBy)
	})
}

func TestExtraConfigOwnership(t *testing.T) {
	const (
		orgID   = int64(1)
		syncUID = "mimir-ds-uid"
	)
	ctx := t.Context()
	signedIn := &user.SignedInUser{}

	setSyncFlag := func(t *testing.T, on bool) {
		require.NoError(t, openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
			featuremgmt.FlagAlertingSyncExternalAlertmanager: {DefaultVariant: "v", Variants: map[string]any{"v": on}},
		})))
		t.Cleanup(func() { _ = openfeature.SetProvider(openfeature.NoopProvider{}) })
	}
	staged := func(identifier, managedBy string) v1.ExtraConfiguration {
		return v1.ExtraConfiguration{
			Identifier: identifier,
			AlertmanagerConfig: `route:
  receiver: staged-receiver
receivers:
  - name: staged-receiver`,
			ManagedBy: managedBy,
		}
	}
	setup := func(t *testing.T, syncOn bool) *MultiOrgAlertmanager {
		setSyncFlag(t, syncOn)
		mam := setupMam(t, &setting.Cfg{
			DataPath: t.TempDir(),
			UnifiedAlerting: setting.UnifiedAlertingSettings{
				AlertmanagerConfigPollInterval: 3 * time.Minute,
				DefaultConfiguration:           defaultConfig,
				ExternalAlertmanagerUID:        syncUID,
			},
		})
		withConfigClient(mam)
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))
		return mam
	}
	save := func(mam *MultiOrgAlertmanager, ec v1.ExtraConfiguration, replace bool) error {
		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, signedIn, noopExtraConfigAuthz{}, ec, replace, false, false)
		return err
	}
	storedOwner := func(t *testing.T, mam *MultiOrgAlertmanager) string {
		raw, err := mam.configStore.GetLatestAlertmanagerConfiguration(ctx, orgID)
		require.NoError(t, err)
		loaded, err := Load([]byte(raw.AlertmanagerConfiguration))
		require.NoError(t, err)
		require.Len(t, loaded.ExtraConfigs, 1)
		return loaded.ExtraConfigs[0].ManagedBy
	}

	t.Run("only sync records an owner", func(t *testing.T) {
		mam := setup(t, true)
		require.NoError(t, save(mam, staged("a", ""), false))
		require.Empty(t, storedOwner(t, mam))

		mam = setup(t, true)
		require.NoError(t, save(mam, staged(syncUID, v1.ExtraConfigManagedByAutoSync), false))
		require.Equal(t, v1.ExtraConfigManagedByAutoSync, storedOwner(t, mam))
	})

	t.Run("auto-sync refuses to overwrite a manually staged slot", func(t *testing.T) {
		mam := setup(t, true)
		require.NoError(t, save(mam, staged(syncUID, ""), false))

		err := save(mam, staged(syncUID, v1.ExtraConfigManagedByAutoSync), false)
		require.ErrorIs(t, err, ErrAlertmanagerExtraConfigManagedManually)
		require.Equal(t, ReasonForeignOwner, ClassifySaveError(err).Reason)
		require.Empty(t, storedOwner(t, mam))
	})

	t.Run("auto-sync overwrites its own slot", func(t *testing.T) {
		mam := setup(t, true)
		require.NoError(t, save(mam, staged(syncUID, v1.ExtraConfigManagedByAutoSync), false))
		require.NoError(t, save(mam, staged(syncUID, v1.ExtraConfigManagedByAutoSync), false))
	})

	t.Run("delete is refused on an active auto-sync slot", func(t *testing.T) {
		mam := setup(t, true)
		require.NoError(t, save(mam, staged(syncUID, v1.ExtraConfigManagedByAutoSync), false))

		require.ErrorIs(t, mam.DeleteExtraConfiguration(ctx, orgID, signedIn, noopExtraConfigAuthz{}, syncUID), ErrAlertmanagerExtraConfigManagedByAutoSync)
		require.Equal(t, v1.ExtraConfigManagedByAutoSync, storedOwner(t, mam))
	})

	t.Run("delete is allowed on a stale auto-sync slot after the sync datasource changes", func(t *testing.T) {
		mam := setup(t, true)
		require.NoError(t, save(mam, staged(syncUID, v1.ExtraConfigManagedByAutoSync), false))

		mam.externalAMSyncer.settings.UnifiedAlerting.ExternalAlertmanagerUID = "other-ds-uid"

		gettable, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettable.ExtraConfigs, 1)
		require.Equal(t, v1.ExtraConfigManagedByManual, gettable.ExtraConfigs[0].ManagedBy)

		require.NoError(t, mam.DeleteExtraConfiguration(ctx, orgID, signedIn, noopExtraConfigAuthz{}, syncUID))
	})

	t.Run("delete of an auto-sync config is refused when the sync identifier cannot be resolved", func(t *testing.T) {
		setSyncFlag(t, true)
		// No ini UID and no client generator, so resolution fails.
		mam := setupMam(t, nil)
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))
		require.NoError(t, save(mam, staged(syncUID, v1.ExtraConfigManagedByAutoSync), false))

		err := mam.DeleteExtraConfiguration(ctx, orgID, signedIn, noopExtraConfigAuthz{}, syncUID)
		require.ErrorContains(t, err, "resolve external alertmanager sync identifier")
		require.Equal(t, v1.ExtraConfigManagedByAutoSync, storedOwner(t, mam))
	})

	t.Run("delete of a manual config still works when the sync identifier cannot be resolved", func(t *testing.T) {
		setSyncFlag(t, true)
		mam := setupMam(t, nil)
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))
		require.NoError(t, save(mam, staged("manual-import", ""), false))

		require.NoError(t, mam.DeleteExtraConfiguration(ctx, orgID, signedIn, noopExtraConfigAuthz{}, "manual-import"))
	})

	t.Run("stored auto-sync owner reads as manual once sync is inactive", func(t *testing.T) {
		mam := setup(t, true)
		require.NoError(t, save(mam, staged(syncUID, v1.ExtraConfigManagedByAutoSync), false))

		gettable, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Equal(t, v1.ExtraConfigManagedByAutoSync, gettable.ExtraConfigs[0].ManagedBy)

		setSyncFlag(t, false)
		gettable, err = mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Equal(t, v1.ExtraConfigManagedByManual, gettable.ExtraConfigs[0].ManagedBy)
	})

	t.Run("delete is allowed on an auto-sync slot once sync is inactive", func(t *testing.T) {
		mam := setup(t, true)
		require.NoError(t, save(mam, staged(syncUID, v1.ExtraConfigManagedByAutoSync), false))

		setSyncFlag(t, false)
		require.NoError(t, mam.DeleteExtraConfiguration(ctx, orgID, signedIn, noopExtraConfigAuthz{}, syncUID))
	})

	t.Run("sync recreates its config after a manual one at the same identifier is deleted", func(t *testing.T) {
		mam := setup(t, true)
		require.NoError(t, save(mam, staged(syncUID, ""), false))

		err := save(mam, staged(syncUID, v1.ExtraConfigManagedByAutoSync), false)
		require.ErrorIs(t, err, ErrAlertmanagerExtraConfigManagedManually)
		require.Equal(t, ReasonForeignOwner, ClassifySaveError(err).Reason)
		require.ErrorContains(t, err, "delete the staged configuration")

		gettable, err := mam.GetAlertmanagerConfiguration(ctx, orgID, false)
		require.NoError(t, err)
		require.Len(t, gettable.ExtraConfigs, 1)
		require.Equal(t, v1.ExtraConfigManagedByManual, gettable.ExtraConfigs[0].ManagedBy)

		require.NoError(t, mam.DeleteExtraConfiguration(ctx, orgID, signedIn, noopExtraConfigAuthz{}, syncUID))
		require.NoError(t, save(mam, staged(syncUID, v1.ExtraConfigManagedByAutoSync), false))
		require.Equal(t, v1.ExtraConfigManagedByAutoSync, storedOwner(t, mam))
	})
}

// fakePayloadSizer returns size for configurations containing match, so a configuration being imported can be
// told apart from the stored one, and 0 for any other configuration.
type fakePayloadSizer struct {
	size  int
	match string

	orgID  int64
	inputs [][]byte
}

func (f *fakePayloadSizer) PayloadSize(_ context.Context, orgID int64, serialized []byte) (int, error) {
	f.orgID = orgID
	f.inputs = append(f.inputs, serialized)
	if strings.Contains(string(serialized), f.match) {
		return f.size, nil
	}
	return 0, nil
}

// enableConfigSizeLimit turns on the alerting.configSizeLimit feature flag for the rest of the test.
func enableConfigSizeLimit(t *testing.T) {
	t.Helper()
	require.NoError(t, openfeature.SetProviderAndWait(memprovider.NewInMemoryProvider(map[string]memprovider.InMemoryFlag{
		featuremgmt.FlagAlertingConfigSizeLimit: {DefaultVariant: "on", Variants: map[string]any{"on": true}},
	})))
	t.Cleanup(func() { _ = openfeature.SetProviderAndWait(openfeature.NoopProvider{}) })
}

func TestMultiOrgAlertmanager_SaveAndApplyConfig_SizeLimitFlagOff(t *testing.T) {
	orgID := int64(1)
	mam := setupMam(t, nil)
	ctx := t.Context()
	require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))
	limits := &mockLimitsProvider{limits: &client.TenantLimits{Config: &client.ConfigLimits{MaxGrafanaConfigSizeBytes: 1}}}
	mam.limitsProvider = limits

	extraConfig := v1.ExtraConfiguration{
		Identifier: "flag-off",
		AlertmanagerConfig: `route:
  receiver: test-receiver
receivers:
  - name: test-receiver`,
	}
	_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, extraConfig, false, false, false)
	require.NoError(t, err, "the size limit must not be enforced while alerting.configSizeLimit is off")
}

func TestMultiOrgAlertmanager_SaveAndApplyConfig_SizeLimit(t *testing.T) {
	enableConfigSizeLimit(t)
	orgID := int64(1)
	limitOf := func(maxBytes int) *mockLimitsProvider {
		return &mockLimitsProvider{limits: &client.TenantLimits{Config: &client.ConfigLimits{MaxGrafanaConfigSizeBytes: maxBytes}}}
	}

	t.Run("extra configuration import is rejected when it exceeds the limit", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := context.Background()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))
		mam.limitsProvider = limitOf(100)

		before, err := mam.getLatestConfigs(ctx)
		require.NoError(t, err)

		extraConfig := v1.ExtraConfiguration{
			Identifier: "too-large",
			AlertmanagerConfig: `route:
  receiver: test-receiver
receivers:
  - name: test-receiver`,
		}
		_, err = mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, extraConfig, false, false, false)
		require.Truef(t, legacy_storage.ErrAlertmanagerConfigSizeExceeded.Base.Is(err), "expected size exceeded error, got %v", err)

		after, err := mam.getLatestConfigs(ctx)
		require.NoError(t, err)
		require.Equal(t, before[orgID].ID, after[orgID].ID, "a rejected import must not store a new configuration")
	})

	t.Run("extra configuration import succeeds when the limit is not exceeded", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := context.Background()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))
		mam.limitsProvider = limitOf(1 << 20)

		extraConfig := v1.ExtraConfiguration{
			Identifier: "fits",
			AlertmanagerConfig: `route:
  receiver: test-receiver
receivers:
  - name: test-receiver`,
		}
		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, extraConfig, false, false, false)
		require.NoError(t, err)
	})

	t.Run("extra configuration import is rejected when the remote payload exceeds the limit", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))
		mam.limitsProvider = limitOf(1 << 20)
		sizer := &fakePayloadSizer{size: 1<<20 + 1, match: "payload-too-large"}
		mam.payloadSizer = sizer

		before, err := mam.getLatestConfigs(ctx)
		require.NoError(t, err)

		extraConfig := v1.ExtraConfiguration{
			Identifier: "payload-too-large",
			AlertmanagerConfig: `route:
  receiver: test-receiver
receivers:
  - name: test-receiver`,
		}
		_, err = mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, extraConfig, false, false, false)
		require.Truef(t, legacy_storage.ErrAlertmanagerConfigSizeExceeded.Base.Is(err), "expected size exceeded error, got %v", err)
		require.Len(t, sizer.inputs, 2, "the stored configuration is measured once the new one is over the limit")
		require.Equal(t, orgID, sizer.orgID)
		require.Contains(t, string(sizer.inputs[0]), "payload-too-large", "the sizer must first receive the configuration being saved")
		require.NotContains(t, string(sizer.inputs[1]), "payload-too-large", "the sizer must then receive the stored configuration")

		after, err := mam.getLatestConfigs(ctx)
		require.NoError(t, err)
		require.Equal(t, before[orgID].ID, after[orgID].ID, "a rejected import must not store a new configuration")
	})

	t.Run("dry-run import reports the size error that the real import would return", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))
		mam.limitsProvider = limitOf(1 << 20)
		sizer := &fakePayloadSizer{size: 1<<20 + 1, match: "dry-run-too-large"}
		mam.payloadSizer = sizer

		extraConfig := v1.ExtraConfiguration{
			Identifier: "dry-run-too-large",
			AlertmanagerConfig: `route:
  receiver: test-receiver
receivers:
  - name: test-receiver`,
		}
		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, extraConfig, false, true, false)
		require.Truef(t, legacy_storage.ErrAlertmanagerConfigSizeExceeded.Base.Is(err), "expected size exceeded error, got %v", err)
		require.Len(t, sizer.inputs, 2)
		require.Contains(t, string(sizer.inputs[0]), "dry-run-too-large")
		require.NotContains(t, string(sizer.inputs[0]), "test-receiver", "the dry run must measure the extra configuration encrypted, as it is stored")
	})

	t.Run("dry-run import succeeds when the payload fits", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))
		mam.limitsProvider = limitOf(1 << 20)
		mam.payloadSizer = &fakePayloadSizer{size: 1 << 20, match: "dry-run-fits"}

		before, err := mam.getLatestConfigs(ctx)
		require.NoError(t, err)

		extraConfig := v1.ExtraConfiguration{
			Identifier: "dry-run-fits",
			AlertmanagerConfig: `route:
  receiver: test-receiver
receivers:
  - name: test-receiver`,
		}
		_, err = mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, extraConfig, false, true, false)
		require.NoError(t, err)

		after, err := mam.getLatestConfigs(ctx)
		require.NoError(t, err)
		require.Equal(t, before[orgID].ID, after[orgID].ID, "a dry run must not store a configuration")
	})

	t.Run("historical restore is rejected when it grows the configuration past the limit", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := context.Background()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		cfgs, err := mam.getLatestConfigs(ctx)
		require.NoError(t, err)
		defaultID := cfgs[orgID].ID

		// Replace the default configuration with a smaller one so that restoring the default grows it.
		small, err := Load([]byte(`{"alertmanager_config":{"route":{"receiver":"r"},"receivers":[{"name":"r"}]}}`))
		require.NoError(t, err)
		require.NoError(t, mam.saveAndApplyConfig(ctx, orgID, mam.alertmanagers[orgID], small, nil))

		mam.limitsProvider = limitOf(100)
		err = mam.ActivateHistoricalConfiguration(ctx, orgID, defaultID)
		require.Truef(t, legacy_storage.ErrAlertmanagerConfigSizeExceeded.Base.Is(err), "expected size exceeded error, got %v", err)
	})

	t.Run("historical restore that does not grow the configuration is allowed", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := context.Background()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		cfgs, err := mam.getLatestConfigs(ctx)
		require.NoError(t, err)
		defaultID := cfgs[orgID].ID

		mam.limitsProvider = limitOf(100)
		require.NoError(t, mam.ActivateHistoricalConfiguration(ctx, orgID, defaultID))
	})

	// An organization already over the limit must be able to shrink its configuration step by step.
	overLimitExtraConfig := v1.ExtraConfiguration{
		Identifier: "imported",
		AlertmanagerConfig: `route:
  receiver: test-receiver
receivers:
  - name: test-receiver`,
	}

	t.Run("historical restore to a smaller version is allowed while over the limit", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))

		cfgs, err := mam.getLatestConfigs(ctx)
		require.NoError(t, err)
		defaultID := cfgs[orgID].ID
		_, err = mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, overLimitExtraConfig, false, false, false)
		require.NoError(t, err)

		// Both the current and the restored configuration are over the limit.
		mam.limitsProvider = limitOf(100)
		require.NoError(t, mam.ActivateHistoricalConfiguration(ctx, orgID, defaultID))
	})

	t.Run("extra configuration delete is allowed while over the limit", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))
		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, overLimitExtraConfig, false, false, false)
		require.NoError(t, err)

		mam.limitsProvider = limitOf(100)
		require.NoError(t, mam.DeleteExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, overLimitExtraConfig.Identifier))
	})

	t.Run("extra configuration import that grows the configuration is rejected while over the limit", func(t *testing.T) {
		mam := setupMam(t, nil)
		ctx := t.Context()
		require.NoError(t, mam.LoadAndSyncAlertmanagersForOrgs(ctx))
		mam.limitsProvider = limitOf(100)

		_, err := mam.SaveAndApplyExtraConfiguration(ctx, orgID, &user.SignedInUser{}, noopExtraConfigAuthz{}, overLimitExtraConfig, false, false, false)
		require.Truef(t, legacy_storage.ErrAlertmanagerConfigSizeExceeded.Base.Is(err), "expected size exceeded error, got %v", err)
	})
}
