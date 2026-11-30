package provisioning

import (
	"context"
	"fmt"

	apisprovisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/pkg/operators/operator"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/controller"
)

var ConnectionOperator = operator.Operator{
	Name:        "provisioning-connection",
	Description: "Watch provisioning connections",
	Logger:      "provisioning-connection-controller",
	Defaults:    operatorDefaults,
	Build: func(rt *operator.Runtime) (*operator.Parts, error) {
		r, err := newProvisioningRunner(rt)
		if err != nil {
			return nil, err
		}
		return &operator.Parts{Run: func(ctx context.Context, ready func()) error {
			return runConnectionController(ctx, r, ready)
		}}, nil
	},
}

func runConnectionController(ctx context.Context, r *ProvisioningRunner, ready func()) error {
	common, err := r.ControllerCommon()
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
		Common:            common,
		Informer:          connInformer,
		ConnectionFactory: connectionFactory,
	})
	if err != nil {
		return err
	}

	return connController.Run(ctx, r.Options.Workers, ready)
}
