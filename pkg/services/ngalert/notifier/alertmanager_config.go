package notifier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/go-openapi/strfmt"
	alertingNotify "github.com/grafana/alerting/notify"
	"github.com/open-feature/go-sdk/openfeature"
	"k8s.io/apimachinery/pkg/util/sets"

	"github.com/grafana/grafana/pkg/apimachinery/errutil"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/merge"
	rulestore "github.com/grafana/grafana/pkg/services/ngalert/store/rules"
	"github.com/grafana/grafana/pkg/services/secrets"
)

// ExtraConfigAuthz is the authorization interface for alertmanager import operations.
type ExtraConfigAuthz interface {
	AuthorizeCreate(ctx context.Context, user identity.Requester) error
	AuthorizeUpdate(ctx context.Context, user identity.Requester, identifier string) error
	AuthorizeDelete(ctx context.Context, user identity.Requester, identifier string) error
	AuthorizePromote(ctx context.Context, user identity.Requester, result merge.MergeResult) error
}

var (
	// ErrAlertmanagerReceiverInUse is primarily meant for when a receiver is used by a rule and is being deleted.
	ErrAlertmanagerReceiverInUse = errutil.BadRequest("alerting.notifications.alertmanager.receiverInUse").MustTemplate("receiver [Name: {{ .Public.Receiver }}] is used by rule: {{ .Error }}",
		errutil.WithPublic(
			"receiver [Name: {{ .Public.Receiver }}] is used by rule",
		))
	// ErrAlertmanagerTimeIntervalInUse is primarily meant for when a time interval is used by a rule and is being deleted.
	ErrAlertmanagerTimeIntervalInUse = errutil.BadRequest("alerting.notifications.alertmanager.intervalInUse").MustTemplate("time interval [Name: {{ .Public.Interval }}] is used by rule: {{ .Error }}",
		errutil.WithPublic(
			"time interval [Name: {{ .Public.Interval }}] is used by rule",
		))

	msgAlertmanagerMultipleExtraConfigsUnsupported = "multiple extra configurations are not supported, found another configuration with identifier: {{ .Public.Identifier }}"
	ErrAlertmanagerMultipleExtraConfigsUnsupported = errutil.Conflict("alerting.notifications.alertmanager.multipleExtraConfigsUnsupported").MustTemplate(
		msgAlertmanagerMultipleExtraConfigsUnsupported,
		errutil.WithPublic(msgAlertmanagerMultipleExtraConfigsUnsupported),
	)

	msgAlertmanagerExtraConfigManagedByAutoSync = "extra configuration with identifier {{ .Public.Identifier }} is managed by external alertmanager sync and cannot be modified while sync is active"
	ErrAlertmanagerExtraConfigManagedByAutoSync = errutil.Conflict("alerting.notifications.alertmanager.extraConfigManagedByAutoSync").MustTemplate(
		msgAlertmanagerExtraConfigManagedByAutoSync,
		errutil.WithPublic(msgAlertmanagerExtraConfigManagedByAutoSync),
	)

	msgAlertmanagerExtraConfigManagedManually = "extra configuration with identifier {{ .Public.Identifier }} was staged manually and will not be overwritten by external alertmanager sync; delete the staged configuration and sync will re-create it"
	ErrAlertmanagerExtraConfigManagedManually = errutil.Conflict("alerting.notifications.alertmanager.extraConfigManagedManually").MustTemplate(
		msgAlertmanagerExtraConfigManagedManually,
		errutil.WithPublic(msgAlertmanagerExtraConfigManagedManually),
	)

	ErrIdentifierAlreadyExists = errutil.BadRequest("alerting.notifications.alertmanager.identifierAlreadyExists").MustTemplate("identifier [{{ .Public.Identifier }}] already used by existing managed routes",
		errutil.WithPublic(
			"Identifier [{{ .Public.Identifier }}] is already used by existing managed routes. Use another identifier or delete the existing route.",
		))

	ErrAlertmanagerExtraConfigNotFound = errutil.NotFound("alerting.notifications.alertmanager.extraConfigNotFound",
		errutil.WithPublicMessage("Extra configuration not found"),
	)
)

type UnknownReceiverError struct {
	UID string
}

func (e UnknownReceiverError) Error() string {
	return fmt.Sprintf("unknown receiver: %s", e.UID)
}

type AlertmanagerConfigRejectedError struct {
	Inner error
}

func (e AlertmanagerConfigRejectedError) Error() string {
	return fmt.Sprintf("failed to save and apply Alertmanager configuration: %s", e.Inner.Error())
}

type configurationStore interface {
	GetLatestAlertmanagerConfiguration(ctx context.Context, orgID int64) (*models.AlertConfiguration, error)
}

type PrepareConfigDeps struct {
	Logger   log.Logger
	Crypto   extraConfigDecrypter
	Routings rulestore.ContactPointRoutingReader
	Features featuremgmt.FeatureToggles
	Limits   alertingNotify.DynamicLimits
}

type extraConfigDecrypter interface {
	DecryptExtraConfigs(ctx context.Context, config *v1.AMConfigV1) error
}

func (moa *MultiOrgAlertmanager) prepareConfigDeps() PrepareConfigDeps {
	return PrepareConfigDeps{
		Logger:   moa.logger,
		Crypto:   moa.Crypto,
		Routings: moa.configStore,
		Features: moa.featureManager,
		Limits:   moa.limits,
	}
}

func (moa *MultiOrgAlertmanager) PrepareConfig(
	ctx context.Context,
	orgID int64,
	cfg *models.AlertConfiguration,
	onInvalid InvalidReceiversAction,
) (alertingNotify.NotificationsConfiguration, error) {
	return PrepareNotificationsConfig(ctx, moa.prepareConfigDeps(), orgID, []byte(cfg.AlertmanagerConfiguration), onInvalid)
}

// PrepareNotificationsConfig parses a serialized configuration, merges extra configurations, and adds managed and
// autogenerated routes, producing the configuration payload sent to Alertmanager.
func PrepareNotificationsConfig(
	ctx context.Context,
	deps PrepareConfigDeps,
	orgID int64,
	raw []byte,
	onInvalid InvalidReceiversAction,
) (alertingNotify.NotificationsConfiguration, error) {
	prepared, err := Load(raw)
	if err != nil {
		return alertingNotify.NotificationsConfiguration{}, fmt.Errorf("failed to parse Alertmanager config: %w", err)
	}

	//nolint:staticcheck // not yet migrated to OpenFeature
	if len(prepared.ExtraConfigs) > 0 && deps.Features.IsEnabledGlobally(featuremgmt.FlagAlertingImportAlertmanagerAPI) {
		if err := deps.Crypto.DecryptExtraConfigs(ctx, prepared); err != nil {
			return alertingNotify.NotificationsConfiguration{}, fmt.Errorf("failed to decrypt external configurations: %w", err)
		}
		mergedConfig, _, err := merge.MergeExtraConfig(ctx, prepared)
		if err != nil {
			return alertingNotify.NotificationsConfiguration{}, fmt.Errorf("failed to merge external configuration: %w", err)
		}
		prepared = &mergedConfig
	}

	// Add managed routes and extra route as managed route to the configuration.
	// Also add extra inhibition rules to the configuration if extra route exists and doesn't conflict with existing
	// route
	routingTree := WithManagedRoutes(prepared)

	if err := AddAutogenConfig(ctx, deps.Logger, deps.Routings, orgID, prepared, routingTree, onInvalid, deps.Features); err != nil {
		return alertingNotify.NotificationsConfiguration{}, err
	}

	return PostableAPIConfigToNotificationsConfiguration(*prepared, routingTree, deps.Limits)
}

func (moa *MultiOrgAlertmanager) SaveAndApplyDefaultConfig(ctx context.Context, orgId int64) error {
	moa.alertmanagersMtx.RLock()
	defer moa.alertmanagersMtx.RUnlock()

	orgAM, err := moa.alertmanagerForOrg(orgId)
	if err != nil {
		return err
	}

	previousConfig, cleanPermissionsErr := moa.configStore.GetLatestAlertmanagerConfiguration(ctx, orgId)

	err = moa.saveAndApplyDefaultConfig(ctx, orgId, orgAM)
	if err != nil {
		return err
	}

	// Attempt to cleanup permissions for receivers that are no longer defined and add defaults for new receivers.
	// Failure should not prevent the default config from being applied.
	if cleanPermissionsErr == nil {
		cleanPermissionsErr = func() error {
			defaultedConfig, err := moa.configStore.GetLatestAlertmanagerConfiguration(ctx, orgId)
			if err != nil {
				return err
			}
			newReceiverUIDs, err := extractReceiverUIDs(defaultedConfig.AlertmanagerConfiguration)
			if err != nil {
				return err
			}
			return moa.cleanPermissions(ctx, orgId, previousConfig, newReceiverUIDs)
		}()
	}
	if cleanPermissionsErr != nil {
		moa.logger.Error("Failed to clean permissions for receivers", "error", cleanPermissionsErr)
	}

	return nil
}

// ApplyConfig will apply the given alertmanager configuration for a given org.
// Can be used to force regeneration of autogenerated routes.
func (moa *MultiOrgAlertmanager) ApplyConfig(ctx context.Context, orgId int64, dbConfig *models.AlertConfiguration) (bool, error) {
	am, err := moa.AlertmanagerFor(orgId)
	if err != nil {
		// It's okay if the alertmanager isn't ready yet, we're changing its config anyway.
		if !errors.Is(err, ErrAlertmanagerNotReady) {
			return false, err
		}
	}

	applied, err := moa.applyConfig(ctx, orgId, am, dbConfig)
	if err != nil {
		return false, fmt.Errorf("failed to apply configuration: %w", err)
	}
	return applied, nil
}

// GetAlertmanagerConfiguration returns the latest alertmanager configuration for a given org.
// If withAutogen is true, the configuration will be augmented with autogenerated routes.
func (moa *MultiOrgAlertmanager) GetAlertmanagerConfiguration(ctx context.Context, org int64, withAutogen bool) (definitions.GettableUserConfig, error) {
	amConfig, err := moa.configStore.GetLatestAlertmanagerConfiguration(ctx, org)
	if err != nil {
		return definitions.GettableUserConfig{}, fmt.Errorf("failed to get latest configuration: %w", err)
	}

	return moa.gettableUserConfigFromAMConfigString(ctx, org, amConfig.AlertmanagerConfiguration, withAutogen)
}

// ActivateHistoricalConfiguration will set the current alertmanager configuration to a previous value based on the provided
// alert_configuration_history id.
func (moa *MultiOrgAlertmanager) ActivateHistoricalConfiguration(ctx context.Context, orgId int64, id int64) error {
	config, err := moa.configStore.GetHistoricalConfiguration(ctx, orgId, id)
	if err != nil {
		return fmt.Errorf("failed to get historical alertmanager configuration: %w", err)
	}

	cfg, err := Load([]byte(config.AlertmanagerConfiguration))
	if err != nil {
		return fmt.Errorf("failed to unmarshal historical alertmanager configuration: %w", err)
	}

	am, err := moa.AlertmanagerFor(orgId)
	if err != nil {
		// It's okay if the alertmanager isn't ready yet, we're changing its config anyway.
		if !errors.Is(err, ErrAlertmanagerNotReady) {
			return err
		}
	}

	previousConfig, cleanPermissionsErr := moa.configStore.GetLatestAlertmanagerConfiguration(ctx, orgId)

	if len(cfg.ExtraConfigs) > 0 {
		if err := moa.Crypto.EncryptExtraConfigs(ctx, cfg); err != nil {
			return fmt.Errorf("failed to encrypt external configurations: %w", err)
		}
	}

	if err := moa.saveAndApplyConfig(ctx, orgId, am, cfg); err != nil {
		if legacy_storage.ErrAlertmanagerConfigSizeExceeded.Base.Is(err) {
			return err
		}
		moa.logger.Error("Unable to save and apply historical alertmanager configuration", "error", err, "org", orgId, "id", id)
		return AlertmanagerConfigRejectedError{err}
	}
	moa.logger.Info("Applied historical alertmanager configuration", "org", orgId, "id", id)

	// Attempt to cleanup permissions for receivers that are no longer defined and add defaults for new receivers.
	// Failure should not prevent the default config from being applied.
	if cleanPermissionsErr == nil {
		cleanPermissionsErr = func() error {
			newReceiverUIDs, err := extractReceiverUIDs(config.AlertmanagerConfiguration)
			if err != nil {
				return err
			}
			return moa.cleanPermissions(ctx, orgId, previousConfig, newReceiverUIDs)
		}()
	}
	if cleanPermissionsErr != nil {
		moa.logger.Error("Failed to clean permissions for receivers", "error", cleanPermissionsErr)
	}

	return nil
}

// GetAppliedAlertmanagerConfigurations returns the last n configurations marked as applied for a given org.
func (moa *MultiOrgAlertmanager) GetAppliedAlertmanagerConfigurations(ctx context.Context, org int64, limit int) ([]*definitions.GettableHistoricUserConfig, error) {
	configs, err := moa.configStore.GetAppliedConfigurations(ctx, org, limit)
	if err != nil {
		return []*definitions.GettableHistoricUserConfig{}, fmt.Errorf("failed to get applied configurations: %w", err)
	}

	gettableHistoricConfigs := make([]*definitions.GettableHistoricUserConfig, 0, len(configs))
	for _, config := range configs {
		appliedAt := strfmt.DateTime(time.Unix(config.LastApplied, 0).UTC())
		gettableConfig, err := moa.gettableUserConfigFromAMConfigString(ctx, org, config.AlertmanagerConfiguration, false)
		if err != nil {
			// If there are invalid records, skip them and return the valid ones.
			moa.logger.Warn("Invalid configuration found in alert configuration history table", "id", config.ID, "orgID", org)
			continue
		}

		gettableHistoricConfig := definitions.GettableHistoricUserConfig{
			ID:                      config.ID,
			TemplateFiles:           gettableConfig.TemplateFiles,
			TemplateFileProvenances: gettableConfig.TemplateFileProvenances,
			AlertmanagerConfig:      gettableConfig.AlertmanagerConfig,
			LastApplied:             &appliedAt,
		}
		gettableHistoricConfigs = append(gettableHistoricConfigs, &gettableHistoricConfig)
	}

	return gettableHistoricConfigs, nil
}

func (moa *MultiOrgAlertmanager) gettableUserConfigFromAMConfigString(ctx context.Context, orgID int64, config string, withAutogen bool) (definitions.GettableUserConfig, error) {
	cfg, err := Load([]byte(config))
	if err != nil {
		return definitions.GettableUserConfig{}, fmt.Errorf("failed to unmarshal alertmanager configuration: %w", err)
	}

	err = moa.Crypto.DecryptExtraConfigs(ctx, cfg)
	if err != nil {
		return definitions.GettableUserConfig{}, fmt.Errorf("failed to decrypt external configurations: %w", err)
	}

	apiConfig := PostableApiAlertingConfigToAPI(cfg.AlertmanagerConfig, cfg.SortedTimeIntervals())

	if withAutogen {
		// We validate the notification settings in a similar way to when we POST.
		// Otherwise, broken settings (e.g. a receiver that doesn't exist) will cause the config returned here to be
		// different than the config currently in-use.
		// TODO: Preferably, we'd be getting the config directly from the in-memory AM so adding the autogen config would not be necessary.
		err := AddAutogenConfig(ctx, moa.logger, moa.configStore, orgID, cfg, apiConfig.Route, LogInvalidReceivers, moa.featureManager)
		if err != nil {
			return definitions.GettableUserConfig{}, err
		}
	}

	result := definitions.GettableUserConfig{
		TemplateFiles: v1.TemplatesToTemplateFiles(cfg.Templates),
		AlertmanagerConfig: definitions.GettableApiAlertingConfig{
			Config: apiConfig,
		},
		ExtraConfigs: ExtraConfigsToAPI(cfg.ExtraConfigs),
	}
	moa.setExtraConfigOrigin(ctx, orgID, result.ExtraConfigs)

	// First we encrypt the secure settings.
	// This is done to ensure that any secure settings incorrectly stored in Settings are encrypted and moved to
	// SecureSettings. This can happen if an integration definition is updated to make a field secure.
	receivers := cfg.GetReceivers()
	if err := EncryptReceiverConfigSettings(receivers, func(ctx context.Context, payload []byte) ([]byte, error) {
		return moa.Crypto.Encrypt(ctx, payload, secrets.WithoutScope())
	}); err != nil {
		return definitions.GettableUserConfig{}, fmt.Errorf("failed to encrypt receivers: %w", err)
	}

	for _, recv := range receivers {
		receivers := make([]*definitions.GettableGrafanaReceiver, 0, len(recv.GrafanaManagedReceivers))
		for _, pr := range recv.GrafanaManagedReceivers {
			secureFields := make(map[string]bool, len(pr.SecureSettings))
			for k := range pr.SecureSettings {
				decryptedValue, err := moa.Crypto.getDecryptedSecret(pr, k)
				if err != nil {
					return definitions.GettableUserConfig{}, fmt.Errorf("failed to decrypt stored secure setting: %w", err)
				}
				if decryptedValue == "" {
					continue
				}
				secureFields[k] = true
			}
			gr := definitions.GettableGrafanaReceiver{
				UID:                   pr.UID,
				Name:                  pr.Name,
				Type:                  pr.Type,
				Version:               pr.Version,
				DisableResolveMessage: pr.DisableResolveMessage,
				Settings:              pr.Settings,
				SecureFields:          secureFields,
			}
			receivers = append(receivers, &gr)
		}
		gettableApiReceiver := definitions.GettableApiReceiver{
			GettableGrafanaReceivers: definitions.GettableGrafanaReceivers{
				GrafanaManagedReceivers: receivers,
			},
		}
		gettableApiReceiver.Name = recv.Name
		result.AlertmanagerConfig.Receivers = append(result.AlertmanagerConfig.Receivers, &gettableApiReceiver)
	}

	result, err = moa.mergeProvenance(ctx, result, orgID)
	if err != nil {
		return definitions.GettableUserConfig{}, err
	}

	return result, nil
}

// activeSyncIdentifier returns the identifier sync currently writes to, or "" when sync is off or unconfigured.
// It returns an error when the identifier cannot be resolved, which is different from "".
// Keep identifier comparisons behind this helper and isOwnedByActiveSync so the identifier can change in one place.
func (moa *MultiOrgAlertmanager) activeSyncIdentifier(ctx context.Context, orgID int64) (string, error) {
	client := openfeature.NewDefaultClient()
	if !client.Boolean(ctx, featuremgmt.FlagAlertingSyncExternalAlertmanager, false, openfeature.TransactionContext(ctx)) {
		return "", nil
	}
	if moa.externalAMSyncer == nil { // nil in tests that bypass NewMultiOrgAlertmanager
		return "", nil
	}
	target, err := moa.externalAMSyncer.resolveSyncTarget(ctx, orgID)
	if err != nil {
		return "", fmt.Errorf("resolve external alertmanager sync identifier: %w", err)
	}
	if target.uid == "" {
		return "", nil
	}
	if target.identifierUnknown {
		// Fail closed like other resolution errors. The UID would make a name-based import deletable.
		return "", fmt.Errorf("resolve external alertmanager sync identifier: recorded identifier unavailable")
	}
	// Sync imports under the recorded name. Comparing against the UID would read its own import as
	// manual and allow deleting it while sync is active.
	return target.identifierOrUID(), nil
}

// isOwnedByActiveSync reports whether sync wrote the config and still writes to its identifier.
// A config left behind by a changed datasource is not owned by active sync.
func isOwnedByActiveSync(identifier, managedBy, activeIdentifier string) bool {
	return activeIdentifier != "" && identifier == activeIdentifier && managedBy == v1.ExtraConfigManagedByAutoSync
}

func (moa *MultiOrgAlertmanager) setExtraConfigOrigin(ctx context.Context, orgID int64, extraConfigs []definitions.ExtraConfiguration) {
	if len(extraConfigs) == 0 {
		return
	}

	activeIdentifier, err := moa.activeSyncIdentifier(ctx, orgID)
	if err != nil {
		// Reads keep working and report manual, as they did before owners were stored.
		moa.logger.Warn("Failed to resolve external AM sync identifier", "err", err, "org_id", orgID)
	}
	for i := range extraConfigs {
		// Only reads as auto-sync while sync writes to it, so the UI still allows revert otherwise.
		if isOwnedByActiveSync(extraConfigs[i].Identifier, extraConfigs[i].ManagedBy, activeIdentifier) {
			extraConfigs[i].ManagedBy = v1.ExtraConfigManagedByAutoSync
		} else {
			extraConfigs[i].ManagedBy = v1.ExtraConfigManagedByManual
		}
	}
}

// modifyAndApplyExtraConfiguration is a helper function that loads the current configuration,
// applies a modification function to the ExtraConfigs, and saves the result.
// If promote is true, the saved config is immediately promoted into the main Grafana config.
// skipSizeCheck is set for removals, which only shrink the configuration, so an organization over the size limit can
// still remove what puts it over.
func (moa *MultiOrgAlertmanager) modifyAndApplyExtraConfiguration(
	ctx context.Context,
	org int64,
	user identity.Requester,
	authz ExtraConfigAuthz,
	modifyFn func([]v1.ExtraConfiguration) ([]v1.ExtraConfiguration, error),
	dryRun bool,
	promote bool,
	skipSizeCheck bool,
) (merge.MergeResult, error) {
	currentCfg, err := moa.configStore.GetLatestAlertmanagerConfiguration(ctx, org)
	if err != nil {
		return merge.MergeResult{}, fmt.Errorf("failed to get current configuration: %w", err)
	}

	cfg, err := Load([]byte(currentCfg.AlertmanagerConfiguration))
	if err != nil {
		return merge.MergeResult{}, fmt.Errorf("failed to unmarshal current alertmanager configuration: %w", err)
	}

	cfg.ExtraConfigs, err = modifyFn(cfg.ExtraConfigs)
	if err != nil {
		if _, ok := errors.AsType[errutil.Error](err); ok {
			return merge.MergeResult{}, err
		}
		return merge.MergeResult{}, fmt.Errorf("failed to apply extra configuration: %w", err)
	}

	for _, c := range cfg.ExtraConfigs {
		_, managedRouteExists := cfg.ManagedRoutes[c.Identifier]
		if managedRouteExists || models.IsDefaultRoutingTreeName(c.Identifier) {
			return merge.MergeResult{}, ErrIdentifierAlreadyExists.Build(errutil.TemplateData{Public: map[string]interface{}{"Identifier": c.Identifier}})
		}
	}

	if err = moa.Crypto.DecryptExtraConfigs(ctx, cfg); err != nil {
		return merge.MergeResult{}, fmt.Errorf("failed to decrypt external configurations: %w", err)
	}

	if promote {
		// Configurations stored before strict import validation may carry unknown fields that promotion would drop.
		for _, c := range cfg.ExtraConfigs {
			if err := c.ValidateStrict(); err != nil {
				return merge.MergeResult{}, err
			}
		}
	}

	mergedConfig, mergeResult, err := merge.MergeExtraConfig(ctx, cfg)
	if err != nil {
		return merge.MergeResult{}, fmt.Errorf("cannot merge imported configuration into Grafana: %w", err)
	}
	if promote {
		if err := authz.AuthorizePromote(ctx, user, mergeResult); err != nil {
			return merge.MergeResult{}, err
		}
		cfg = &mergedConfig
	}

	// Encrypted before the dry-run check so a dry run measures the same configuration a real save would store.
	if err := moa.Crypto.EncryptExtraConfigs(ctx, cfg); err != nil {
		return merge.MergeResult{}, fmt.Errorf("failed to encrypt external configurations: %w", err)
	}

	if dryRun {
		if _, err := moa.validateConfigSize(ctx, org, cfg); err != nil {
			return merge.MergeResult{}, err
		}
		moa.logger.Debug("Dry run: extra configuration validated successfully", "org", org)
		return mergeResult, nil
	}

	am, err := moa.AlertmanagerFor(org)
	if err != nil {
		// It's okay if the alertmanager isn't ready yet, we're changing its config anyway.
		if !errors.Is(err, ErrAlertmanagerNotReady) {
			return merge.MergeResult{}, err
		}
	}

	var saveErr error
	if skipSizeCheck {
		serialized, err := legacy_storage.SerializeAlertmanagerConfig(*cfg)
		if err != nil {
			return merge.MergeResult{}, fmt.Errorf("failed to serialize to the Alertmanager configuration: %w", err)
		}
		saveErr = moa.saveAndApplySerializedConfig(ctx, org, am, serialized)
	} else {
		saveErr = moa.saveAndApplyConfig(ctx, org, am, cfg)
	}
	if err := saveErr; err != nil {
		if legacy_storage.ErrAlertmanagerConfigSizeExceeded.Base.Is(err) {
			return merge.MergeResult{}, err
		}
		moa.logger.Error("Unable to save and apply alertmanager configuration with extra config", "error", err, "org", org)
		return merge.MergeResult{}, AlertmanagerConfigRejectedError{err}
	}

	moa.logger.Info("Applied alertmanager configuration with extra config", "org", org, "promoted", promote)
	return mergeResult, nil
}

// SaveAndApplyExtraConfiguration adds or replaces an ExtraConfiguration while preserving the main AlertmanagerConfig.
// If promote is true, the configuration is immediately promoted into the main config before saving.
func (moa *MultiOrgAlertmanager) SaveAndApplyExtraConfiguration(ctx context.Context, org int64, user identity.Requester, authz ExtraConfigAuthz, extraConfig v1.ExtraConfiguration, replace, dryRun, promote bool) (merge.MergeResult, error) {
	modifyFunc := func(configs []v1.ExtraConfiguration) ([]v1.ExtraConfiguration, error) {
		if replace {
			// When replacing all configs, authorize deletion for each config with a different identifier.
			for _, c := range configs {
				if c.Identifier != extraConfig.Identifier {
					if err := authz.AuthorizeDelete(ctx, user, c.Identifier); err != nil {
						return nil, err
					}
				}
			}
		} else {
			// for now we validate that after the update there will be just one extra config.
			for _, c := range configs {
				if c.Identifier != extraConfig.Identifier {
					return nil, ErrAlertmanagerMultipleExtraConfigsUnsupported.Build(errutil.TemplateData{Public: map[string]interface{}{"Identifier": c.Identifier}})
				}
			}
		}

		if err := checkSyncDoesNotOverwriteManual(configs, extraConfig); err != nil {
			return nil, err
		}

		isNew := true
		for _, c := range configs {
			if c.Identifier == extraConfig.Identifier {
				isNew = false
				break
			}
		}
		if isNew {
			if err := authz.AuthorizeCreate(ctx, user); err != nil {
				return nil, err
			}
		} else {
			if err := authz.AuthorizeUpdate(ctx, user, extraConfig.Identifier); err != nil {
				return nil, err
			}
		}

		return []v1.ExtraConfiguration{extraConfig}, nil
	}

	result, err := moa.modifyAndApplyExtraConfiguration(ctx, org, user, authz, modifyFunc, dryRun, promote, false)
	if err != nil {
		return merge.MergeResult{}, err
	}

	if dryRun {
		moa.logger.Info("Dry run: validated alertmanager configuration with extra config", "org", org, "identifier", extraConfig.Identifier)
	} else {
		moa.logger.Info("Applied alertmanager configuration with extra config", "org", org, "identifier", extraConfig.Identifier, "promoted", promote)
	}
	return result, nil
}

// checkSyncDoesNotOverwriteManual stops sync from overwriting a config that was not written by sync.
// A config with no recorded owner counts as manual.
func checkSyncDoesNotOverwriteManual(existing []v1.ExtraConfiguration, incoming v1.ExtraConfiguration) error {
	if incoming.ManagedBy != v1.ExtraConfigManagedByAutoSync {
		return nil
	}
	for _, c := range existing {
		if c.Identifier == incoming.Identifier && c.ManagedBy != v1.ExtraConfigManagedByAutoSync {
			return ErrAlertmanagerExtraConfigManagedManually.Build(errutil.TemplateData{Public: map[string]interface{}{"Identifier": c.Identifier}})
		}
	}
	return nil
}

// DeleteExtraConfiguration deletes an ExtraConfiguration by its identifier while preserving the main AlertmanagerConfig.
func (moa *MultiOrgAlertmanager) DeleteExtraConfiguration(ctx context.Context, org int64, user identity.Requester, authz ExtraConfigAuthz, identifier string) error {
	activeIdentifier, resolveErr := moa.activeSyncIdentifier(ctx, org)
	modifyFunc := func(configs []v1.ExtraConfiguration) ([]v1.ExtraConfiguration, error) {
		if err := authz.AuthorizeDelete(ctx, user, identifier); err != nil {
			return nil, err
		}
		for _, c := range configs {
			if c.Identifier != identifier || c.ManagedBy != v1.ExtraConfigManagedByAutoSync {
				continue
			}
			// Without the active identifier we cannot tell whether sync still writes to this config.
			if resolveErr != nil {
				return nil, resolveErr
			}
			if isOwnedByActiveSync(c.Identifier, c.ManagedBy, activeIdentifier) {
				return nil, ErrAlertmanagerExtraConfigManagedByAutoSync.Build(errutil.TemplateData{Public: map[string]interface{}{"Identifier": identifier}})
			}
		}
		filtered := make([]v1.ExtraConfiguration, 0, len(configs))
		for _, ec := range configs {
			if ec.Identifier != identifier {
				filtered = append(filtered, ec)
			}
		}
		return filtered, nil
	}

	_, err := moa.modifyAndApplyExtraConfiguration(ctx, org, user, authz, modifyFunc, false, false, true)
	return err
}

// PromoteExtraConfiguration promotes an extra configuration to the Grafana configuration.
func (moa *MultiOrgAlertmanager) PromoteExtraConfiguration(ctx context.Context, org int64, user identity.Requester, authz ExtraConfigAuthz, identifier string) (merge.MergeResult, error) {
	result, err := moa.modifyAndApplyExtraConfiguration(ctx, org, user, authz, func(configurations []v1.ExtraConfiguration) ([]v1.ExtraConfiguration, error) {
		if len(configurations) == 0 || configurations[0].Identifier != identifier { // TODO when we support multiple extra configs, this will need to be changed.
			return nil, ErrAlertmanagerExtraConfigNotFound.Errorf("extra configuration with identifier %q not found", identifier)
		}
		return configurations, nil
	}, false, true, false)
	if err != nil {
		return merge.MergeResult{}, err
	}
	moa.logger.Info("Alertmanager configuration has been merged into Grafana", append(result.LogContext(), "org", org)...)
	return result, nil
}

type provisioningStore interface {
	GetProvenance(ctx context.Context, o models.Provisionable, org int64) (models.Provenance, error)
	GetProvenances(ctx context.Context, org int64, resourceType string) (map[string]models.Provenance, error)
	GetProvenancesByUIDs(ctx context.Context, org int64, resourceType string, uids []string) (map[string]models.Provenance, error)
	SetProvenance(ctx context.Context, o models.Provisionable, org int64, p models.Provenance) error
	DeleteProvenance(ctx context.Context, o models.Provisionable, org int64) error
	GetManagerProperties(ctx context.Context, o models.Provisionable, org int64) (utils.ManagerProperties, error)
	GetAllManagerProperties(ctx context.Context, org int64, resourceType string) (map[string]utils.ManagerProperties, error)
	SetManagerProperties(ctx context.Context, o models.Provisionable, org int64, m utils.ManagerProperties) error
}

func (moa *MultiOrgAlertmanager) mergeProvenance(ctx context.Context, config definitions.GettableUserConfig, org int64) (definitions.GettableUserConfig, error) {
	if config.AlertmanagerConfig.Route != nil {
		provenance, err := moa.ProvStore.GetProvenance(ctx, config.AlertmanagerConfig.Route, org)
		if err != nil {
			return definitions.GettableUserConfig{}, err
		}
		config.AlertmanagerConfig.Route.Provenance = definitions.Provenance(provenance)
	}

	cp := definitions.EmbeddedContactPoint{}
	cpProvs, err := moa.ProvStore.GetProvenances(ctx, org, cp.ResourceType())
	if err != nil {
		return definitions.GettableUserConfig{}, err
	}
	for _, receiver := range config.AlertmanagerConfig.Receivers {
		for _, contactPoint := range receiver.GrafanaManagedReceivers {
			if provenance, exists := cpProvs[contactPoint.UID]; exists {
				contactPoint.Provenance = definitions.Provenance(provenance)
			}
		}
	}

	tmplProvs, err := moa.ProvStore.GetProvenances(ctx, org, (&v1.TemplateGroup{}).ResourceType())
	if err != nil {
		return definitions.GettableUserConfig{}, nil
	}
	config.TemplateFileProvenances = make(map[string]definitions.Provenance, len(tmplProvs))
	for key, provenance := range tmplProvs {
		config.TemplateFileProvenances[key] = definitions.Provenance(provenance)
	}

	mtProvs, err := moa.ProvStore.GetProvenances(ctx, org, (&v1.TimeInterval{}).ResourceType())
	if err != nil {
		return definitions.GettableUserConfig{}, nil
	}
	config.AlertmanagerConfig.MuteTimeProvenances = make(map[string]definitions.Provenance, len(mtProvs))
	for key, provenance := range mtProvs {
		config.AlertmanagerConfig.MuteTimeProvenances[key] = definitions.Provenance(provenance)
	}

	return config, nil
}

// cleanPermissions will remove permissions for receivers that are no longer defined in the new configuration and
// set default permissions for new receivers. Receivers are identified by UID, which permissions are keyed by and which
// is unaffected by a rename, so a receiver that merely has a different name keeps its permissions.
func (moa *MultiOrgAlertmanager) cleanPermissions(ctx context.Context, orgID int64, previousConfig *models.AlertConfiguration, newUIDs sets.Set[string]) error {
	previousUIDs, err := extractReceiverUIDs(previousConfig.AlertmanagerConfiguration)
	if err != nil {
		return fmt.Errorf("failed to extract receivers from previous configuration: %w", err)
	}

	var errs []error
	for uid := range previousUIDs.Difference(newUIDs) { // Deleted receivers.
		if err := moa.receiverResourcePermissions.DeleteResourcePermissions(ctx, orgID, uid); err != nil {
			errs = append(errs, fmt.Errorf("failed to delete permissions for receiver %s: %w", uid, err))
		}
	}

	for uid := range newUIDs.Difference(previousUIDs) { // Added receivers.
		moa.receiverResourcePermissions.SetDefaultPermissions(ctx, orgID, nil, uid)
	}

	return errors.Join(errs...)
}

// extractReceiverUIDs extracts the resolved receiver UIDs from the raw Alertmanager configuration. Unmarshalling
// ignores fields unrelated to receivers, making it more resilient to invalid configurations. A receiver with no
// persisted uid (a legacy row never resaved since UID persistence was introduced) falls back to its name-derived UID,
// see v1.ResolveReceiverUID.
func extractReceiverUIDs(rawConfig string) (sets.Set[string], error) {
	// Slimmed down version of the Alertmanager configuration to extract receivers. This is more resilient to
	// invalid configurations when all we are interested in is name/uid.
	type receiverUserConfig struct {
		AlertmanagerConfig struct {
			Receivers []struct {
				Name string `yaml:"name" json:"name"`
				UID  string `yaml:"uid" json:"uid"`
			} `yaml:"receivers,omitempty" json:"receivers,omitempty"`
		} `yaml:"alertmanager_config" json:"alertmanager_config"`
	}

	cfg := &receiverUserConfig{}
	if err := json.Unmarshal([]byte(rawConfig), cfg); err != nil {
		return nil, fmt.Errorf("unable to parse Alertmanager configuration: %w", err)
	}

	uids := make(sets.Set[string], len(cfg.AlertmanagerConfig.Receivers))
	for _, r := range cfg.AlertmanagerConfig.Receivers {
		uids.Insert(string(v1.ResolveReceiverUID(r.UID, r.Name)))
	}

	return uids, nil
}

// applyConfig is a helper method for preparing the db onfiguration and then applying it to the given alertmanager.
func (moa *MultiOrgAlertmanager) applyConfig(ctx context.Context, orgID int64, am Alertmanager, dbConfig *models.AlertConfiguration) (bool, error) {
	cfg, err := moa.PrepareConfig(ctx, orgID, dbConfig, LogInvalidReceivers)
	if err != nil {
		return false, fmt.Errorf("unable to prepare configuration: %w", err)
	}

	changed, err := am.ApplyConfig(ctx, cfg)
	if err != nil {
		return false, fmt.Errorf("failed to apply configuration: %w", err)
	}

	if changed {
		markConfigCmd := models.MarkConfigurationAsAppliedCmd{
			OrgID:             orgID,
			ConfigurationHash: dbConfig.ConfigurationHash,
		}
		err = moa.configStore.MarkConfigurationAsApplied(ctx, &markConfigCmd)
		if err != nil {
			return changed, fmt.Errorf("unable to mark configuration as applied: %w", err)
		}
	}
	return changed, nil
}

func newSaveAMConfigCmd(cfg string, orgID int64, isDefault bool) *models.SaveAlertmanagerConfigurationCmd {
	return &models.SaveAlertmanagerConfigurationCmd{
		AlertmanagerConfiguration: cfg,
		Default:                   isDefault,
		ConfigurationVersion:      fmt.Sprintf("v%d", models.AlertConfigurationVersion),
		OrgID:                     orgID,
		LastApplied:               time.Now().UTC().Unix(),
	}
}

// saveAndApplyConfig saves a full legacy configuration blob to the database and applies the configuration to the Alertmanager.
// This should not be generally used but exists to facilitate operations that rely on the legacy blob config:
// - Create/Update ExtraConfig, whose storage currently piggybacks on the legacy AMConfigDB blob.
// - Config version history revert, which will eventually need to be replaced with per-resource version history.
//
// The size limit is checked before taking the lock so a slow limits lookup does not block other writers.
func (moa *MultiOrgAlertmanager) saveAndApplyConfig(ctx context.Context, orgID int64, am Alertmanager, cfg *v1.AMConfigV1) error {
	cfgToSave, err := moa.validateConfigSize(ctx, orgID, cfg)
	if err != nil {
		return err
	}
	return moa.saveAndApplySerializedConfig(ctx, orgID, am, cfgToSave)
}

// saveAndApplySerializedConfig saves and applies a serialized configuration without checking its size.
func (moa *MultiOrgAlertmanager) saveAndApplySerializedConfig(ctx context.Context, orgID int64, am Alertmanager, serialized []byte) error {
	moa.alertmanagersMtx.RLock()
	defer moa.alertmanagersMtx.RUnlock()

	return moa.saveAndApplyCmd(ctx, orgID, am, newSaveAMConfigCmd(string(serialized), orgID, false), ErrorOnInvalidReceivers) // Rollback on error.
}

// validateConfigSize serializes the configuration as it would be stored and rejects it if it exceeds the remote
// Alertmanager size limit. It returns the serialized configuration.
func (moa *MultiOrgAlertmanager) validateConfigSize(ctx context.Context, orgID int64, cfg *v1.AMConfigV1) ([]byte, error) {
	serialized, err := legacy_storage.SerializeAlertmanagerConfig(*cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to serialize to the Alertmanager configuration: %w", err)
	}
	if err := legacy_storage.ValidateConfigSize(ctx, moa.limitsProvider, moa.payloadSizer, moa.logger, orgID, serialized); err != nil {
		return nil, err
	}
	return serialized, nil
}

// saveAndApplyDefaultConfig is a helper method for resetting the configuration to default.
// Caller should lock the alertmanagersMtx.
func (moa *MultiOrgAlertmanager) saveAndApplyDefaultConfig(ctx context.Context, orgID int64, am Alertmanager) error {
	return moa.saveAndApplyCmd(ctx, orgID, am, newSaveAMConfigCmd(moa.settings.UnifiedAlerting.DefaultConfiguration, orgID, true), LogInvalidReceivers)
}

// saveAndApplyCmd is a helper method for saving and applying a configuration.
// Caller should lock the alertmanagersMtx.
func (moa *MultiOrgAlertmanager) saveAndApplyCmd(ctx context.Context, orgID int64, am Alertmanager, cmd *models.SaveAlertmanagerConfigurationCmd, onInvalid InvalidReceiversAction) error {
	return moa.configStore.SaveAlertmanagerConfigurationWithCallback(ctx, cmd, func(dbConfig models.AlertConfiguration) error {
		cfg, err := moa.PrepareConfig(ctx, orgID, &dbConfig, onInvalid)
		if err != nil {
			return err
		}
		_, err = am.ApplyConfig(ctx, cfg)
		return err
	})
}
