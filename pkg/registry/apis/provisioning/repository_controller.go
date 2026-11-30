package provisioning

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	clientrest "k8s.io/client-go/rest"

	provisioningapis "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/inprocess"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/controller"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

// repoControllerWorkers is the worker count of the repository and connection controllers.
const repoControllerWorkers = 1

const defaultWebhookSecretRotationInterval = 30 * 24 * time.Hour

// RepositoryControllerServiceName is the background-service module name of
// [RepositoryControllerService].
const RepositoryControllerServiceName = "provisioning-repository-controller"

// ConnectionControllerServiceName is the background-service module name of the
// connection controller, which pkg/registry/operators hosts in-process.
const ConnectionControllerServiceName = "provisioning-connection-controller"

// RepositoryControllerService runs the repository controller in the Grafana
// process once the provisioning API is served.
type RepositoryControllerService struct {
	*inprocessService

	informer                      controllerInformer
	webhookSecretRotationInterval time.Duration
}

// ProvideRepositoryControllerService is called by Wire. Depending on the
// builder orders it after [RegisterAPIService], which registers the
// provisioning API group with the API server.
func ProvideRepositoryControllerService(
	cfg *setting.Cfg,
	builder *APIBuilder,
	bootstrap *BootstrapService,
	subscriber nats.Subscriber,
	registry prometheus.Registerer,
	tracer tracing.Tracer,
	unified resource.ResourceClient,
	informerMetrics *InformerMetrics,
) *RepositoryControllerService {
	webhookSecretRotationInterval := cfg.ProvisioningWebhookSecretRotationInterval
	if webhookSecretRotationInterval <= 0 {
		webhookSecretRotationInterval = defaultWebhookSecretRotationInterval
	}
	s := &RepositoryControllerService{
		informer:                      newControllerInformer(cfg, unified, informerMetrics),
		webhookSecretRotationInterval: webhookSecretRotationInterval,
	}
	// A changed or cleared bootstrap_path must be applied before the
	// controller syncs the repository it replaces.
	awaitStart := func(ctx context.Context) (*clientrest.Config, error) {
		restConfig, err := builder.AwaitLoopbackConfig(ctx)
		if err != nil {
			return nil, err
		}
		select {
		case <-bootstrap.Done():
			return restConfig, nil
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	}
	opts := inprocess.Options{Tracer: tracer, Subscriber: subscriber, Disabled: cfg.DisableControllers}
	s.inprocessService = newControllerService(RepositoryControllerServiceName, builder, cfg, registry, awaitStart, opts, s.runController)
	return s
}

func (s *RepositoryControllerService) runController(ctx context.Context, common controller.Deps) error {
	b := s.builder
	repoController, err := controller.ProvideRepositoryController(controller.RepositoryControllerDeps{
		Deps:                          common,
		Informer:                      s.informer.forResource(provisioningapis.RepositoryResourceInfo.GroupVersionResource()),
		RepoFactory:                   b.repoFactory,
		ConnectionFactory:             b.connectionFactory,
		ResourceLister:                b.resourceLister,
		Clients:                       b.clients,
		Validator:                     b.repoValidator,
		QuotaGetter:                   b.quotaGetter,
		IncrementalPolicy:             b.incrementalPolicy,
		ParallelOperations:            10,
		MinSyncInterval:               b.minSyncInterval,
		WebhookSecretRotationInterval: s.webhookSecretRotationInterval,
	})
	if err != nil {
		return err
	}
	return repoController.Run(ctx, repoControllerWorkers, func() {}, func() {})
}
