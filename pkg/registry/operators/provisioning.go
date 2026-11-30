package operators

import (
	"context"

	"github.com/prometheus/client_golang/prometheus"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientrest "k8s.io/client-go/rest"

	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/inprocess"
	provisioningoperators "github.com/grafana/grafana/pkg/operators/provisioning"
	"github.com/grafana/grafana/pkg/operators/runner"
	provisioningapis "github.com/grafana/grafana/pkg/registry/apis/provisioning"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
)

// ConnectionControllerService runs the standalone provisioning-connection
// operator in the Grafana process once the provisioning API is served.
type ConnectionControllerService struct {
	*inprocess.Service
}

// ProvideConnectionControllerService is called by Wire. It hands the operator
// the provisioning API's connection factory and reads informer keys from
// unified storage, the two services the loopback clients cannot build.
func ProvideConnectionControllerService(
	cfg *setting.Cfg,
	builder *provisioningapis.APIBuilder,
	subscriber nats.Subscriber,
	registry prometheus.Registerer,
	tracer tracing.Tracer,
	unified resource.ResourceClient,
	informerMetrics *provisioningapis.InformerMetrics,
) *ConnectionControllerService {
	opts := inprocess.Options{Tracer: tracer, Subscriber: subscriber, Disabled: cfg.DisableControllers}
	if builder == nil {
		opts.Disabled = true
		return newConnectionControllerService(cfg, registry, nil, nil, opts)
	}
	return newConnectionControllerService(cfg, registry, builder.AwaitLoopbackConfig, []provisioningoperators.Option{
		provisioningoperators.WithConnectionFactory(builder.GetConnectionFactory()),
		provisioningoperators.WithKeysLister(func(gvr schema.GroupVersionResource) keysapi.Lister {
			return keysapi.NewGRPCLister(unified, gvr)
		}),
		provisioningoperators.WithInformerMetrics(informerMetrics.ControllerMetrics),
	}, opts)
}

func newConnectionControllerService(cfg *setting.Cfg, registry prometheus.Registerer, awaitStart func(context.Context) (*clientrest.Config, error), deps []provisioningoperators.Option, opts inprocess.Options) *ConnectionControllerService {
	op := provisioningoperators.NewConnectionOperator(deps...)
	op.Name = provisioningapis.ConnectionControllerServiceName
	opts.Settings = provisioningControllerSettings(cfg)
	return &ConnectionControllerService{Service: inprocess.New(op, cfg, registry, awaitStart, opts)}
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
