package operators

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientrest "k8s.io/client-go/rest"

	"github.com/grafana/grafana/apps/provisioning/pkg/connection"
	"github.com/grafana/grafana/apps/provisioning/pkg/quotas"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/inprocess"
	provisioningoperators "github.com/grafana/grafana/pkg/operators/provisioning"
	"github.com/grafana/grafana/pkg/operators/runner"
	provisioningapis "github.com/grafana/grafana/pkg/registry/apis/provisioning"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/informer"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs/jobqueue"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/webhooks/pullrequest"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/services/rendering"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

const defaultWebhookSecretRotationInterval = 30 * 24 * time.Hour

// The provisioning operators run in the Grafana process once the provisioning
// API is served. Each runs its standalone definition, handed the provisioning
// API's services through options and the settings the server reads from
// [provisioning] instead of [operator].

type RepositoryControllerService struct{ *inprocess.Service }

type ConnectionControllerService struct{ *inprocess.Service }

type JobQueueService struct{ *inprocess.Service }

type JobCleanupService struct{ *inprocess.Service }

type HistoryJobCleanupService struct{ *inprocess.Service }

// provisioningAPI is what the operators take from the provisioning API builder.
type provisioningAPI interface {
	// AwaitLoopbackConfig returns once the provisioning API is served.
	AwaitLoopbackConfig(ctx context.Context) (*clientrest.Config, error)
	GetRepoFactory() repository.Factory
	GetConnectionFactory() connection.Factory
	GetResourceClients() resources.ClientFactory
	GetResourceLister() resources.ResourceLister
	GetRepoValidator() repository.Validator
	GetQuotaGetter() quotas.QuotaGetter
	HistoryWriter() jobs.HistoryWriter
}

// bootstrapSignal reports when the bootstrap repository has been reconciled.
type bootstrapSignal interface {
	Done() <-chan struct{}
}

// provisioningHost holds what every in-process provisioning operator shares.
// Without the provisioning API, api is nil and every operator is disabled.
type provisioningHost struct {
	cfg             *setting.Cfg
	api             provisioningAPI
	registry        prometheus.Registerer
	keys            func(gvr schema.GroupVersionResource) keysapi.Lister
	informerMetrics *informer.ControllerMetrics
}

// newProvisioningHost reads informer keys from unified storage. Depending on
// the builder orders each operator after the provisioning API group is
// registered with the API server.
func newProvisioningHost(cfg *setting.Cfg, builder *provisioningapis.APIBuilder, registry prometheus.Registerer, unified resource.ResourceClient, informerMetrics *provisioningapis.InformerMetrics) provisioningHost {
	h := provisioningHost{
		cfg:      cfg,
		registry: registry,
		keys: func(gvr schema.GroupVersionResource) keysapi.Lister {
			return keysapi.NewGRPCLister(unified, gvr)
		},
		informerMetrics: informerMetrics.ControllerMetrics,
	}
	if builder != nil {
		h.api = builder
	}
	return h
}

// options hands the operator the provisioning API's services, which loopback
// clients cannot build. The resource clients resolve every group through the
// API server's config, which routes the kinds only the router serves.
func (h provisioningHost) options(extra ...provisioningoperators.Option) []provisioningoperators.Option {
	return append([]provisioningoperators.Option{
		provisioningoperators.WithRepositoryFactory(h.api.GetRepoFactory()),
		provisioningoperators.WithConnectionFactory(h.api.GetConnectionFactory()),
		provisioningoperators.WithResourceClients(h.api.GetResourceClients()),
		provisioningoperators.WithResourceLister(h.api.GetResourceLister()),
		provisioningoperators.WithRepositoryValidator(h.api.GetRepoValidator()),
		provisioningoperators.WithQuotaGetter(h.api.GetQuotaGetter()),
		provisioningoperators.WithHistoryWriter(h.api.HistoryWriter()),
		provisioningoperators.WithKeysLister(h.keys),
		provisioningoperators.WithInformerMetrics(h.informerMetrics),
	}, extra...)
}

// start runs the operator newOp declares once the provisioning API is served,
// or once awaitStart returns when set. Without the provisioning API it is
// disabled and never built.
func (h provisioningHost) start(name string, newOp func(...provisioningoperators.Option) runner.Operator, awaitStart func(context.Context) (*clientrest.Config, error), opts inprocess.Options, extra ...provisioningoperators.Option) *inprocess.Service {
	if h.api == nil {
		opts.Disabled = true
		return runInProcess(h.cfg, h.registry, name, newOp(), nil, opts)
	}
	if awaitStart == nil {
		awaitStart = h.api.AwaitLoopbackConfig
	}
	return runInProcess(h.cfg, h.registry, name, newOp(h.options(extra...)...), awaitStart, opts)
}

// runInProcess runs op under name, the module name the server orders it by.
func runInProcess(cfg *setting.Cfg, registry prometheus.Registerer, name string, op runner.Operator, awaitStart func(context.Context) (*clientrest.Config, error), opts inprocess.Options) *inprocess.Service {
	op.Name = name
	opts.Disabled = opts.Disabled || cfg.DisableControllers
	opts.Settings = provisioningControllerSettings(cfg)
	return inprocess.New(op, cfg, registry, awaitStart, opts)
}

// ProvideRepositoryControllerService is called by Wire.
func ProvideRepositoryControllerService(
	cfg *setting.Cfg,
	builder *provisioningapis.APIBuilder,
	bootstrap *provisioningapis.BootstrapService,
	subscriber nats.Subscriber,
	registry prometheus.Registerer,
	tracer tracing.Tracer,
	unified resource.ResourceClient,
	informerMetrics *provisioningapis.InformerMetrics,
) *RepositoryControllerService {
	return newProvisioningHost(cfg, builder, registry, unified, informerMetrics).repositoryController(bootstrap, inprocess.Options{Tracer: tracer, Subscriber: subscriber})
}

func (h provisioningHost) repositoryController(bootstrap bootstrapSignal, opts inprocess.Options) *RepositoryControllerService {
	var awaitStart func(context.Context) (*clientrest.Config, error)
	if h.api != nil {
		awaitStart = awaitBootstrap(h.api, bootstrap)
	}
	return &RepositoryControllerService{h.start(provisioningapis.RepositoryControllerServiceName, provisioningoperators.NewRepoOperator, awaitStart, opts,
		provisioningoperators.WithRepositorySettings(repositorySettings(h.cfg)))}
}

// awaitBootstrap waits for the bootstrap repository as well as the API: a
// changed or cleared bootstrap_path must be applied before the controller
// syncs the repository it replaces.
func awaitBootstrap(api provisioningAPI, bootstrap bootstrapSignal) func(context.Context) (*clientrest.Config, error) {
	return func(ctx context.Context) (*clientrest.Config, error) {
		restConfig, err := api.AwaitLoopbackConfig(ctx)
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
}

// ProvideConnectionControllerService is called by Wire.
func ProvideConnectionControllerService(
	cfg *setting.Cfg,
	builder *provisioningapis.APIBuilder,
	subscriber nats.Subscriber,
	registry prometheus.Registerer,
	tracer tracing.Tracer,
	unified resource.ResourceClient,
	informerMetrics *provisioningapis.InformerMetrics,
) *ConnectionControllerService {
	return newProvisioningHost(cfg, builder, registry, unified, informerMetrics).connectionController(inprocess.Options{Tracer: tracer, Subscriber: subscriber})
}

func (h provisioningHost) connectionController(opts inprocess.Options) *ConnectionControllerService {
	return &ConnectionControllerService{h.start(provisioningapis.ConnectionControllerServiceName, provisioningoperators.NewConnectionOperator, nil, opts)}
}

// ProvideJobQueueService is called by Wire.
func ProvideJobQueueService(
	cfg *setting.Cfg,
	builder *provisioningapis.APIBuilder,
	subscriber nats.Subscriber,
	registry prometheus.Registerer,
	tracer tracing.Tracer,
	unified resource.ResourceClient,
	informerMetrics *provisioningapis.InformerMetrics,
	renderer rendering.Service,
) *JobQueueService {
	h := newProvisioningHost(cfg, builder, registry, unified, informerMetrics)
	return h.jobQueue(pullrequest.NewScreenshotRenderer(renderer, unified), inprocess.Options{Tracer: tracer, Subscriber: subscriber})
}

func (h provisioningHost) jobQueue(screenshots pullrequest.ScreenshotRenderer, opts inprocess.Options) *JobQueueService {
	return &JobQueueService{h.start(provisioningapis.JobQueueServiceName, provisioningoperators.NewJobQueueOperator, nil, opts,
		provisioningoperators.WithJobQueueConfig(jobQueueConfig(h.cfg)),
		provisioningoperators.WithScreenshotRenderer(screenshots),
		provisioningoperators.WithPullRequestURLs(pullrequest.URLsFromConfig(h.cfg)),
	)}
}

// ProvideJobCleanupService is called by Wire.
func ProvideJobCleanupService(
	cfg *setting.Cfg,
	builder *provisioningapis.APIBuilder,
	registry prometheus.Registerer,
	tracer tracing.Tracer,
	unified resource.ResourceClient,
	informerMetrics *provisioningapis.InformerMetrics,
) *JobCleanupService {
	return newProvisioningHost(cfg, builder, registry, unified, informerMetrics).jobCleanup(inprocess.Options{Tracer: tracer})
}

func (h provisioningHost) jobCleanup(opts inprocess.Options) *JobCleanupService {
	return &JobCleanupService{h.start(provisioningapis.JobCleanupServiceName, provisioningoperators.NewJobCleanupOperator, nil, opts,
		provisioningoperators.WithJobsSettings(provisioningoperators.JobsSettings{ClaimExpiry: jobs.ClaimExpiry}),
	)}
}

// ProvideHistoryJobCleanupService is called by Wire.
func ProvideHistoryJobCleanupService(
	cfg *setting.Cfg,
	builder *provisioningapis.APIBuilder,
	registry prometheus.Registerer,
	tracer tracing.Tracer,
	unified resource.ResourceClient,
	informerMetrics *provisioningapis.InformerMetrics,
) *HistoryJobCleanupService {
	return newProvisioningHost(cfg, builder, registry, unified, informerMetrics).historyJobCleanup(inprocess.Options{Tracer: tracer})
}

// historyJobCleanup is disabled when job history is not recorded through the
// provisioning API, as with Loki: then there are no HistoricJobs to clean.
func (h provisioningHost) historyJobCleanup(opts inprocess.Options) *HistoryJobCleanupService {
	opts.Disabled = h.api != nil && h.api.HistoryWriter() != nil
	return &HistoryJobCleanupService{h.start(provisioningapis.HistoryJobCleanupServiceName, provisioningoperators.NewHistoryCleanupOperator, nil, opts,
		provisioningoperators.WithJobsSettings(provisioningoperators.JobsSettings{HistoryExpiration: historyExpiration(h.cfg)}),
	)}
}

// repositorySettings reads the repository controller settings from
// [provisioning], whose defaults differ from the standalone operator's.
func repositorySettings(cfg *setting.Cfg) provisioningoperators.RepositorySettings {
	rotation := cfg.ProvisioningWebhookSecretRotationInterval
	if rotation <= 0 {
		rotation = defaultWebhookSecretRotationInterval
	}
	return provisioningoperators.RepositorySettings{
		AllowImageRendering:           cfg.ProvisioningAllowImageRendering,
		MaxIncrementalChanges:         cfg.ProvisioningMaxIncrementalChanges,
		ParallelOperations:            10,
		MinSyncInterval:               cfg.ProvisioningMinSyncInterval,
		WebhookSecretRotationInterval: rotation,
	}
}

func jobQueueConfig(cfg *setting.Cfg) jobqueue.Config {
	// The jobs informer resyncs on job_poll_interval rather than the
	// controllers' resync_interval, preserving the job pickup cadence (and
	// config key) of the polling design this replaced.
	jobPollInterval := cfg.ProvisioningJobPollInterval
	if jobPollInterval <= 0 {
		jobPollInterval = setting.ProvisioningJobPollIntervalDefault
	}
	return jobqueue.Config{
		ConcurrentDrivers: 3,
		MaxJobTimeout:     20 * time.Minute,
		JobInterval:       jobPollInterval,
		// A third of the claim expiry gives three renewal attempts before the
		// cleanup controller considers a running job abandoned.
		LeaseRenewalInterval: jobs.ClaimExpiry / 3,
		MaxSyncWorkers:       10,
		MaxFileSize:          cfg.ProvisioningMaxFileSize,
		SyncResourceTimeout:  cfg.ProvisioningSyncResourceTimeout,
		AllowImageRendering:  cfg.ProvisioningAllowImageRendering,
	}
}

func historyExpiration(cfg *setting.Cfg) time.Duration {
	if cfg.ProvisioningHistoryExpiration <= 0 {
		return setting.ProvisioningHistoryExpirationDefault
	}
	return cfg.ProvisioningHistoryExpiration
}

// provisioningControllerSettings reads the in-process controllers' options
// from [provisioning], the section that configures them in the server.
func provisioningControllerSettings(cfg *setting.Cfg) runner.Options {
	resync := cfg.ProvisioningControllerResyncInterval
	if resync <= 0 {
		resync = setting.ProvisioningControllerResyncIntervalDefault
	}
	return runner.Options{Resync: resync}
}
