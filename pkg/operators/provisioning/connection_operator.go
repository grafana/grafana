package provisioning

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/open-feature/go-sdk/openfeature"

	"github.com/grafana/grafana-app-sdk/metrics"
	"github.com/grafana/grafana-app-sdk/operator"
	"github.com/grafana/grafana-app-sdk/resource"
	"github.com/grafana/grafana-app-sdk/resourcebus"
	apisprovisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/controller"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/informer"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	unifiedresource "github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcewatch/natsbus"
)

var ConnectionOperator = NewConnectionOperator(withRegisteredRunnerOptions())

// NewConnectionOperator declares the connection operator with services its
// host supplies. In the Grafana server it needs [WithConnectionFactory]: the
// default factory decrypts through the secrets service with token exchange,
// which loopback clients do not provide.
func NewConnectionOperator(opts ...Option) runner.Operator {
	return runner.Operator{
		Name:        "provisioning-connection",
		Description: "Watch provisioning connections",
		Logger:      "provisioning-connection-controller",
		Defaults:    operatorDefaults,
		Build: func(rt *runner.Runtime) (*runner.Parts, error) {
			r, err := newProvisioningRunner(rt, opts...)
			if err != nil {
				return nil, err
			}
			return &runner.Parts{Run: func(ctx context.Context, ready func()) error {
				return runConnectionController(ctx, r, ready)
			}}, nil
		},
	}
}

func runConnectionController(ctx context.Context, r *ProvisioningRunner, ready func()) error {
	common, err := r.ControllerDeps()
	if err != nil {
		return err
	}

	connInformer, err := r.ControllerInformer(apisprovisioning.ConnectionResourceInfo.GroupVersionResource())
	if err != nil {
		return err
	}

	connectionFactory, err := r.ConnectionFactory()
	if err != nil {
		return fmt.Errorf("failed to setup connection factory: %w", err)
	}

	deps := controller.ConnectionControllerDeps{
		Deps:              common,
		Informer:          connInformer,
		ConnectionFactory: connectionFactory,
	}
	if nats.Enabled(common.Subscriber) && openfeature.NewDefaultClient().Boolean(ctx, featuremgmt.FlagAppPlatformSdkNatsInformers, false, openfeature.TransactionContext(ctx)) {
		pilotCtx, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		bus := natsbus.ProvideSubscriber(common.Subscriber, cancel)
		err := runSDKConnectionController(pilotCtx, r, deps, bus, ready)
		if cause := context.Cause(pilotCtx); cause != nil && ctx.Err() == nil {
			return fmt.Errorf("SDK connection informer lost NATS delivery: %w", cause)
		}
		return err
	}
	connController, err := controller.ProvideConnectionController(deps)
	if err != nil {
		return err
	}

	return connController.Run(ctx, r.Options.Workers, ready)
}

func runSDKConnectionController(ctx context.Context, r *ProvisioningRunner, deps controller.ConnectionControllerDeps, bus resourcebus.Subscriber, ready func()) error {
	eventMetrics := operator.NewInformerEventMetrics(operator.InformerEventMetricsConfig{
		MetricsConfig: metrics.Config{
			Namespace:                      "grafana_provisioning",
			NativeHistogramBucketFactor:    1.1,
			NativeHistogramMaxBucketNumber: 160,
		},
		ResourceVersionTime: func(version string) time.Time {
			rv, err := strconv.ParseInt(version, 10, 64)
			if err != nil || rv <= 0 {
				return time.Time{}
			}
			return unifiedresource.ResourceVersionTime(rv)
		},
	})
	for _, collector := range eventMetrics.PrometheusCollectors() {
		if err := r.Registerer.Register(collector); err != nil {
			return fmt.Errorf("register SDK connection informer metrics: %w", err)
		}
	}
	config := runner.NewSDKAppConfig(*r.provisioningRESTCfg,
		operator.NewBusRecovery(bus, resourcebus.Group{Name: informer.QueueGroup, Delivery: resourcebus.GroupDeliveryRoundRobin},
			operator.BusRecoveryDefaults{AllowDegradedStart: true}))
	supplier := config.InformerConfig.InformerSupplier
	config.InformerConfig.InformerSupplier = func(kind resource.Kind, clients resource.ClientGenerator, opts operator.InformerOptions) (operator.Informer, error) {
		opts.EventMetrics = eventMetrics
		return supplier(kind, clients, opts)
	}
	return controller.RunConnectionApp(ctx, deps, config, r.Options.Workers, ready)
}
