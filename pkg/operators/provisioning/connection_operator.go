package provisioning

import (
	"context"
	"fmt"

	apisprovisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/controller"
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

	connController, err := controller.ProvideConnectionController(controller.ConnectionControllerDeps{
		Deps:              common,
		Informer:          connInformer,
		ConnectionFactory: connectionFactory,
	})
	if err != nil {
		return err
	}

	return connController.Run(ctx, r.Options.Workers, ready)
}
