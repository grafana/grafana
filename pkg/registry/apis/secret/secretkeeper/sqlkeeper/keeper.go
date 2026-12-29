package sqlkeeper

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/grafana/grafana-app-sdk/logging"
	secretv1beta1 "github.com/grafana/grafana/apps/secret/pkg/apis/secret/v1beta1"
	"github.com/grafana/grafana/apps/secret/pkg/decrypt"
	"github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/registry/apis/secret/secretkeeper/metrics"
	"github.com/grafana/grafana/pkg/registry/apis/secret/xkube"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/puzpuzpuz/xsync/v4"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

type SQLKeeper struct {
	tracer            trace.Tracer
	encryptionManager contracts.EncryptionManager
	store             contracts.EncryptedValueStorage
	metrics           *metrics.KeeperMetrics
}

var _ contracts.Keeper = (*SQLKeeper)(nil)

func NewSQLKeeper(
	tracer trace.Tracer,
	encryptionManager contracts.EncryptionManager,
	store contracts.EncryptedValueStorage,
	migrationExecutor contracts.EncryptedValueMigrationExecutor,
	reg prometheus.Registerer,
	cfg *setting.Cfg,
) (*SQLKeeper, error) {
	// Only run the migration if running as an MT api server
	if cfg.SecretsManagement.RunDataKeyMigration && cfg.SecretsManagement.RunSecretsDBMigrations {
		// Run the encrypted value store migration before anything else, otherwise operations may fail
		// TODO: This does not need to be here forever, but we may currently have on-prem deployments using GSM, so it needs to be here for now.
		// Periodically assess whether it is safe to remove - most likely for G13 should be fine.
		log := logging.FromContext(context.Background())
		log.Debug("sqlkeeper: executing encrypted value store migration")
		rowsAffected, err := migrationExecutor.Execute(context.Background())
		log.Debug("sqlkeeper: encrypted value store migration completed", "rows_affected", rowsAffected)
		if err != nil {
			return nil, fmt.Errorf("error encountered during encrypted value store migration: %w", err)
		}
	}

	return &SQLKeeper{
		tracer:            tracer,
		encryptionManager: encryptionManager,
		store:             store,
		metrics:           metrics.NewKeeperMetrics(reg),
	}, nil
}

func (s *SQLKeeper) Store(ctx context.Context, cfg secretv1beta1.KeeperConfig, namespace xkube.Namespace, name string, version int64, exposedValueOrRef string) (contracts.ExternalID, error) {
	ctx, span := s.tracer.Start(ctx, "SQLKeeper.Store",
		trace.WithAttributes(
			attribute.String("namespace", namespace.String()),
			attribute.String("name", name),
			attribute.Int64("version", version)),
	)
	defer span.End()

	start := time.Now()
	encryptedData, err := s.encryptionManager.Encrypt(ctx, namespace, []byte(exposedValueOrRef), contracts.EncryptionOption{})
	if err != nil {
		return "", fmt.Errorf("unable to encrypt value: %w", err)
	}

	_, err = s.store.Create(ctx, namespace, name, version, encryptedData)
	if err != nil {
		return "", fmt.Errorf("unable to store encrypted value: %w", err)
	}

	s.metrics.StoreDuration.WithLabelValues(string(cfg.Type())).Observe(time.Since(start).Seconds())

	// An external id is not required to interact with the sql keeper.
	// An empty string is returned just to comply with the Keeper interface.
	return contracts.ExternalID(""), nil
}

func (s *SQLKeeper) Expose(ctx context.Context, cfg secretv1beta1.KeeperConfig, namespace xkube.Namespace, name string, version int64) (secretv1beta1.ExposedSecureValue, error) {
	ctx, span := s.tracer.Start(ctx, "SQLKeeper.Expose", trace.WithAttributes(
		attribute.String("namespace", namespace.String()),
		attribute.String("name", name),
		attribute.Int64("version", version),
	))
	defer span.End()

	start := time.Now()
	encryptedValue, err := s.store.Get(ctx, namespace, name, version)
	if err != nil {
		return "", fmt.Errorf("unable to get encrypted value: %w", err)
	}

	exposedBytes, err := s.encryptionManager.Decrypt(ctx, namespace, encryptedValue.EncryptedPayload, contracts.EncryptionOption{})
	if err != nil {
		return "", fmt.Errorf("unable to decrypt value: %w", err)
	}

	exposedValue := secretv1beta1.NewExposedSecureValue(string(exposedBytes))
	s.metrics.ExposeDuration.WithLabelValues(string(cfg.Type())).Observe(time.Since(start).Seconds())

	return exposedValue, nil
}

func (s *SQLKeeper) ExposeMany(ctx context.Context, cfg secretv1beta1.KeeperConfig, namespace xkube.Namespace, secureValues []*secretv1beta1.SecureValue) (contracts.DecryptManyResult, error) {
	getManyReq := make(map[string]int64, len(secureValues))
	nameVersions := make([]string, 0, len(secureValues))
	for _, sv := range secureValues {
		getManyReq[sv.Name] = sv.Status.Version
		nameVersions = append(nameVersions, sv.Name+":"+strconv.Itoa(int(sv.Status.Version)))
	}

	ctx, span := s.tracer.Start(ctx, "SQLKeeper.ExposeMany", trace.WithAttributes(
		attribute.String("namespace", namespace.String()),
		attribute.StringSlice("nameAndVersions", nameVersions),
	))
	defer span.End()

	start := time.Now()
	defer func() {
		s.metrics.ExposeManyDuration.WithLabelValues(string(cfg.Type())).Observe(time.Since(start).Seconds())
	}()

	encryptedValues, err := s.store.GetMany(ctx, namespace, getManyReq)
	if err != nil {
		return nil, fmt.Errorf("unable to get encrypted values: %w", err)
	}

	exposed := xsync.NewMap[string, decrypt.DecryptResult](xsync.WithPresize(len(secureValues)))
	var group sync.WaitGroup
	for name, encryptedValue := range encryptedValues {
		group.Go(func() {
			exposedBytes, err := s.encryptionManager.Decrypt(ctx, namespace, encryptedValue.EncryptedPayload, contracts.EncryptionOption{})
			if err != nil {
				exposed.Store(name, decrypt.NewDecryptResultErr(err))
				return
			}
			exposedValue := secretv1beta1.NewExposedSecureValue(string(exposedBytes))
			exposed.Store(name, decrypt.NewDecryptResultValue(&exposedValue))
		})
	}
	group.Wait()

	return exposed, nil
}

func (s *SQLKeeper) RetrieveReference(ctx context.Context, cfg secretv1beta1.KeeperConfig, namespace xkube.Namespace, ref string) (secretv1beta1.ExposedSecureValue, error) {
	return "", fmt.Errorf("reference is not implemented by the SQLKeeper")
}

func (s *SQLKeeper) Delete(ctx context.Context, cfg secretv1beta1.KeeperConfig, namespace xkube.Namespace, name string, version int64) error {
	ctx, span := s.tracer.Start(ctx, "SQLKeeper.Delete", trace.WithAttributes(
		attribute.String("namespace", namespace.String()),
		attribute.String("name", name),
		attribute.Int64("version", version),
	))
	defer span.End()

	start := time.Now()
	err := s.store.Delete(ctx, namespace, name, version)
	if err != nil {
		return fmt.Errorf("failed to delete encrypted value: %w", err)
	}

	s.metrics.DeleteDuration.WithLabelValues(string(cfg.Type())).Observe(time.Since(start).Seconds())

	return nil
}
