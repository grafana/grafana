package provisioning

import (
	"context"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage"
	ngrulesvc "github.com/grafana/grafana/pkg/services/ngalert/rules"
	rulestore "github.com/grafana/grafana/pkg/services/ngalert/store/rules"
	"github.com/grafana/grafana/pkg/services/quota"
)

type alertmanagerConfigStore interface {
	Get(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error)
	Save(ctx context.Context, revision *legacy_storage.ConfigRevision, orgID int64) error
}

// ProvisioningStore is a store of provisioning data for arbitrary objects.
// It also carries richer manager properties (kind + identity) for app-platform
// consumers, with the legacy provenance column kept in sync for backwards
// compatibility.
//
//go:generate mockery --name ProvisioningStore --structname MockProvisioningStore --inpackage --filename provisioning_store_mock.go --with-expecter
type ProvisioningStore interface {
	GetProvenance(ctx context.Context, o models.Provisionable, org int64) (models.Provenance, error)
	GetProvenances(ctx context.Context, org int64, resourceType string) (map[string]models.Provenance, error)
	GetProvenancesByUIDs(ctx context.Context, org int64, resourceType string, uids []string) (map[string]models.Provenance, error)
	SetProvenance(ctx context.Context, o models.Provisionable, org int64, p models.Provenance) error
	DeleteProvenance(ctx context.Context, o models.Provisionable, org int64) error

	// GetManagerProperties returns the full ManagerProperties for an object.
	// For rows written by legacy code (manager_kind is empty), it falls back to
	// deriving ManagerProperties from the provenance column.
	GetManagerProperties(ctx context.Context, o models.Provisionable, org int64) (utils.ManagerProperties, error)

	// GetAllManagerProperties returns all ManagerProperties for a given org and resource type.
	GetAllManagerProperties(ctx context.Context, org int64, resourceType string) (map[string]utils.ManagerProperties, error)

	// SetManagerProperties stores ManagerProperties for an object, also deriving and
	// storing the legacy provenance column for backwards compatibility.
	// Prefer this over SetProvenance when the caller has full manager info.
	SetManagerProperties(ctx context.Context, o models.Provisionable, org int64, m utils.ManagerProperties) error

	// SetSourceURL sets or clears the source URL stored on the provenance row.
	// An empty sourceURL clears it. The URL is not part of the provenance or manager upserts.
	SetSourceURL(ctx context.Context, o models.Provisionable, org int64, sourceURL string) error
	// GetSourceURL returns the stored source URL, or an empty string when none is stored.
	GetSourceURL(ctx context.Context, o models.Provisionable, org int64) (string, error)
	// GetSourceURLs returns non-empty source URLs for an org and resource type, keyed by record key.
	GetSourceURLs(ctx context.Context, org int64, resourceType string) (map[string]string, error)
	// GetSourceURLsByUIDs returns non-empty source URLs for the given record keys.
	GetSourceURLsByUIDs(ctx context.Context, org int64, resourceType string, uids []string) (map[string]string, error)
}

// TransactionManager represents the ability to issue and close transactions through contexts.
type TransactionManager interface {
	InTransaction(ctx context.Context, work func(ctx context.Context) error) error
}

// RuleStore represents the ability to persist and query alert rules.
type RuleStore interface {
	rulestore.RuleReader
	rulestore.RuleGroupIntervalReader
	rulestore.RuleWriter
	rulestore.RuleVersionReader
	ngrulesvc.DeltaCalculator
}

// QuotaChecker represents the ability to evaluate whether quotas are met.
//
//go:generate mockery --name QuotaChecker --structname MockQuotaChecker --inpackage --filename quota_checker_mock.go --with-expecter
type QuotaChecker interface {
	CheckQuotaReached(ctx context.Context, target quota.TargetSrv, scopeParams *quota.ScopeParameters) (bool, error)
}
