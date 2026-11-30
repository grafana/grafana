package provisioning

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/operators/inprocess"
	"github.com/grafana/grafana/pkg/registry"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/controller"
	"github.com/grafana/grafana/pkg/setting"
)

// HistoryJobCleanupServiceName is the background-service module name of
// [HistoryJobCleanupService].
const HistoryJobCleanupServiceName = "provisioning-history-job-cleanup"

var _ registry.CanBeDisabled = (*HistoryJobCleanupService)(nil)

// HistoryJobCleanupService deletes expired HistoricJobs in the Grafana process
// once the provisioning API is served, until shutdown.
type HistoryJobCleanupService struct {
	*inprocessService

	expiration time.Duration
}

// ProvideHistoryJobCleanupService is called by Wire. Depending on the builder
// orders it after [RegisterAPIService], which registers the provisioning API
// group with the API server.
func ProvideHistoryJobCleanupService(cfg *setting.Cfg, builder *APIBuilder, subscriber nats.Subscriber, registry prometheus.Registerer) *HistoryJobCleanupService {
	expiration := cfg.ProvisioningHistoryExpiration
	if expiration <= 0 {
		expiration = setting.ProvisioningHistoryExpirationDefault
	}
	s := &HistoryJobCleanupService{expiration: expiration}
	opts := inprocess.Options{Subscriber: subscriber, Disabled: cfg.DisableControllers}
	s.inprocessService = newControllerService(HistoryJobCleanupServiceName, builder, cfg, registry, builder.awaitLoopbackConfig, opts, s.runController)
	return s
}

// IsDisabled implements registry.CanBeDisabled. Loki-backed history stores no
// HistoricJobs, so there is nothing to clean.
func (s *HistoryJobCleanupService) IsDisabled() bool {
	return s.inprocessService.IsDisabled() || (s.builder.jobHistoryConfig != nil && s.builder.jobHistoryConfig.Loki != nil)
}

func (s *HistoryJobCleanupService) runController(ctx context.Context, common controller.Deps) error {
	source, err := controller.ProvideHistoryJobCleanup(ctx, nats.Enabled(common.Subscriber), common.Client, s.expiration)
	if err != nil {
		return err
	}
	source.Run(ctx.Done())
	return nil
}
