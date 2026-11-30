package legacy_storage

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/open-feature/go-sdk/openfeature"

	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1/store"
	"github.com/grafana/grafana/pkg/services/ngalert/remote/client"
)

type crypto interface {
	EncryptExtraConfigs(ctx context.Context, config *v1.AMConfigV1) error
	DecryptExtraConfigs(ctx context.Context, config *v1.AMConfigV1) error
}

type amConfigStore interface {
	GetLatestAlertmanagerConfiguration(ctx context.Context, orgID int64) (*models.AlertConfiguration, error)
	UpdateAlertmanagerConfiguration(ctx context.Context, cmd *models.SaveAlertmanagerConfigurationCmd) error
}

func DeserializeAlertmanagerConfig(config []byte) (*store.AMConfigDB, error) {
	result := store.AMConfigDB{}
	if err := json.Unmarshal(config, &result); err != nil {
		return nil, makeErrBadAlertmanagerConfiguration(err)
	}
	return &result, nil
}

func SerializeAlertmanagerConfig(config v1.AMConfigV1) ([]byte, error) {
	dbModel, err := v1.ToDBModel(&config)
	if err != nil {
		return nil, err
	}
	return json.Marshal(dbModel)
}

// LimitsProvider fetches config size limits
type LimitsProvider interface {
	GetLimits(ctx context.Context) (*client.TenantLimits, error)
}

// PayloadSizer estimates the size of the generated configuration payload
type PayloadSizer interface {
	PayloadSize(ctx context.Context, orgID int64, serialized []byte) (int, error)
}

// NoopLimitsProvider reports no config size limits
type NoopLimitsProvider struct{}

func (NoopLimitsProvider) GetLimits(context.Context) (*client.TenantLimits, error) {
	return nil, nil
}

// StoredSizeSizer measures the stored configuration
type StoredSizeSizer struct{}

func (StoredSizeSizer) PayloadSize(_ context.Context, _ int64, serialized []byte) (int, error) {
	return len(serialized), nil
}

type ConfigRevision struct {
	Config           *v1.AMConfigV1
	ConcurrencyToken string
	Version          string
}
type alertmanagerConfigStoreImpl struct {
	store    amConfigStore
	crypto   crypto
	features featuremgmt.FeatureToggles
	limits   LimitsProvider
	sizer    PayloadSizer
	logger   log.Logger
}

func NewAlertmanagerConfigStore(store amConfigStore, crypto crypto, features featuremgmt.FeatureToggles) *alertmanagerConfigStoreImpl {
	return &alertmanagerConfigStoreImpl{
		store:    store,
		crypto:   crypto,
		features: features,
		limits:   NoopLimitsProvider{},
		sizer:    StoredSizeSizer{},
		logger:   log.New("ngalert.notifier.config-store"),
	}
}

// WithLimitsProvider returns a copy of the store that rejects configurations exceeding the remote Alertmanager size limit.
func (a *alertmanagerConfigStoreImpl) WithLimitsProvider(p LimitsProvider) *alertmanagerConfigStoreImpl {
	c := *a
	c.limits = p
	return &c
}

// WithPayloadSizer returns a copy of the store that measures configuration payload size.
func (a *alertmanagerConfigStoreImpl) WithPayloadSizer(s PayloadSizer) *alertmanagerConfigStoreImpl {
	c := *a
	c.sizer = s
	return &c
}

func (a alertmanagerConfigStoreImpl) Get(ctx context.Context, orgID int64) (*ConfigRevision, error) {
	alertManagerConfig, err := a.store.GetLatestAlertmanagerConfiguration(ctx, orgID)
	if err != nil {
		return nil, err
	}

	if alertManagerConfig == nil {
		return nil, ErrNoAlertmanagerConfiguration.Errorf("")
	}

	concurrencyToken := alertManagerConfig.ConfigurationHash
	dbCfg, err := DeserializeAlertmanagerConfig([]byte(alertManagerConfig.AlertmanagerConfiguration))
	if err != nil {
		return nil, err
	}
	cfg := v1.ToModel(dbCfg)

	err = a.crypto.DecryptExtraConfigs(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt extra configurations: %w", err)
	}

	return &ConfigRevision{
		Config:           cfg,
		ConcurrencyToken: concurrencyToken,
		Version:          alertManagerConfig.ConfigurationVersion,
	}, nil
}

func (a alertmanagerConfigStoreImpl) Save(ctx context.Context, revision *ConfigRevision, orgID int64) error {
	err := a.crypto.EncryptExtraConfigs(ctx, revision.Config)
	if err != nil {
		return fmt.Errorf("failed to encrypt extra configurations: %w", err)
	}

	serialized, err := SerializeAlertmanagerConfig(*revision.Config)
	if err != nil {
		return err
	}
	return a.store.UpdateAlertmanagerConfiguration(ctx, &models.SaveAlertmanagerConfigurationCmd{
		AlertmanagerConfiguration: string(serialized),
		ConfigurationVersion:      revision.Version,
		FetchedConfigurationHash:  revision.ConcurrencyToken,
		Default:                   false,
		OrgID:                     orgID,
	})
}

// ValidateSize rejects a revision that exceeds the remote Alertmanager size limit.
func (a alertmanagerConfigStoreImpl) ValidateSize(ctx context.Context, revision *ConfigRevision, orgID int64) error {
	if !openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagAlertingConfigSizeLimit, false, openfeature.TransactionContext(ctx)) {
		return nil
	}

	// Create a copy of the configuration to measure payload size, so that the original revision is not modified by the encryption step.
	cfg := *revision.Config
	cfg.ExtraConfigs = slices.Clone(cfg.ExtraConfigs)
	if err := a.crypto.EncryptExtraConfigs(ctx, &cfg); err != nil {
		return fmt.Errorf("failed to encrypt extra configurations: %w", err)
	}
	serialized, err := SerializeAlertmanagerConfig(cfg)
	if err != nil {
		return err
	}
	return ValidateConfigSize(ctx, a.limits, a.sizer, a.logger, orgID, serialized)
}

// ValidateConfigSize rejects a configuration that exceeds the remote Alertmanager size limit.
func ValidateConfigSize(ctx context.Context, provider LimitsProvider, sizer PayloadSizer, logger log.Logger, orgID int64, serialized []byte) error {
	if !openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagAlertingConfigSizeLimit, false, openfeature.TransactionContext(ctx)) {
		return nil
	}

	limits, err := provider.GetLimits(ctx)
	if err != nil {
		if logger != nil {
			// Fails open so that writes are not blocked if remote limits are unavailable.
			// Matches existing behavior of template limit check.
			logger.Warn("Failed to fetch limits, skipping config size validation", "error", err)
		}
		return nil
	}
	hasLimits := limits != nil && limits.Config != nil && limits.Config.MaxGrafanaConfigSizeBytes > 0
	if !hasLimits {
		// No size limit is set, so skip the check.
		return nil
	}

	size, err := sizer.PayloadSize(ctx, orgID, serialized)
	if err != nil {
		if logger != nil {
			logger.Warn("Failed to estimate new Alertmanager payload size", "error", err)
		}
		return err
	}

	limit := limits.Config.MaxGrafanaConfigSizeBytes
	if size <= limit {
		// Payload is within the limit.
		return nil
	}
	// Payload exceeds the limit.
	return makeErrAlertmanagerConfigSizeExceeded(size, limit)
}
