package provisioning

import (
	"context"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
	clientrest "k8s.io/client-go/rest"

	provisioningapis "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	clientset "github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned"
	"github.com/grafana/grafana/pkg/operators/inprocess"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/controller"
	"github.com/grafana/grafana/pkg/setting"
)

// inprocessService hosts a provisioning service in the Grafana process as an
// operator: it waits until the provisioning API is served and then runs on the
// post-start hook's loopback config until shutdown.
//
// Controllers run on the loopback config rather than a routed one because
// their writes carry the provisioning requester, and the router strips the
// loopback credentials before a remote backend.
type inprocessService struct {
	*inprocess.Service

	builder *APIBuilder
	run     func(ctx context.Context, rt *runner.Runtime, restConfig *clientrest.Config) error
}

// newInprocessService hosts run under name once awaitStart returns.
//
// Its operator wraps this package's services and runs only in-process; the
// standalone definitions of the same controllers are in
// pkg/operators/provisioning, until the two are unified.
func newInprocessService(name string, builder *APIBuilder, cfg *setting.Cfg, registerer prometheus.Registerer, awaitStart func(ctx context.Context) (*clientrest.Config, error), opts inprocess.Options, run func(ctx context.Context, rt *runner.Runtime, restConfig *clientrest.Config) error) *inprocessService {
	s := &inprocessService{builder: builder, run: run}
	op := runner.Operator{
		Name: name,
		Build: func(rt *runner.Runtime) (*runner.Parts, error) {
			restConfig, err := rt.Clients.RESTConfig("provisioning_server_url", provisioningapis.GROUP)
			if err != nil {
				return nil, err
			}
			return &runner.Parts{Run: func(ctx context.Context, _ func()) error {
				return s.run(ctx, rt, restConfig)
			}}, nil
		},
	}
	s.Service = inprocess.New(op, cfg, registerer, awaitStart, opts)
	return s
}

// IsDisabled implements registry.CanBeDisabled.
func (s *inprocessService) IsDisabled() bool {
	return s.builder == nil || s.Service.IsDisabled()
}

// newControllerService is an inprocessService for a provisioning controller:
// it runs with controller.Deps completed by a client for the provisioning API.
func newControllerService(name string, builder *APIBuilder, cfg *setting.Cfg, registerer prometheus.Registerer, awaitStart func(ctx context.Context) (*clientrest.Config, error), opts inprocess.Options, run func(ctx context.Context, common controller.Deps) error) *inprocessService {
	return newInprocessService(name, builder, cfg, registerer, awaitStart, opts, func(ctx context.Context, rt *runner.Runtime, restConfig *clientrest.Config) error {
		client, err := clientset.NewForConfig(restConfig)
		if err != nil {
			return fmt.Errorf("create provisioning clientset: %w", err)
		}
		return run(ctx, controller.Deps{Client: client, Subscriber: rt.Subscriber, Registry: rt.Registerer, Tracer: rt.Tracer})
	})
}
