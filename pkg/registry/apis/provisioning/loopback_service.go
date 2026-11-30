package provisioning

import (
	"context"
	"fmt"

	clientrest "k8s.io/client-go/rest"

	provisioningapis "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	clientset "github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned"
	"github.com/grafana/grafana/pkg/operators/inprocess"
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/controller"
)

// loopbackService hosts a provisioning service in the Grafana process: once
// the provisioning API is served, it runs on the post-start hook's loopback
// config until shutdown.
//
// Services run on the loopback config rather than a routed one because their
// writes carry the provisioning requester, and the router strips the loopback
// credentials before a remote backend.
type loopbackService struct {
	*inprocess.Service

	builder *APIBuilder
	run     func(ctx context.Context, rt *runner.Runtime) error
}

// newLoopbackService hosts run with deps. A nil builder disables it; waitFor,
// when set, also delays run until it is closed.
func newLoopbackService(name string, builder *APIBuilder, deps inprocess.Deps, waitFor <-chan struct{}, run func(ctx context.Context, rt *runner.Runtime) error) *loopbackService {
	s := &loopbackService{builder: builder, run: run}
	deps.Disabled = deps.Disabled || builder == nil
	deps.Start = func(ctx context.Context) (*clientrest.Config, error) {
		restConfig, err := s.builder.awaitLoopbackConfig(ctx)
		if err != nil || waitFor == nil {
			return restConfig, err
		}
		select {
		case <-waitFor:
			return restConfig, nil
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	}
	op := runner.Operator{Name: name, Build: func(rt *runner.Runtime) (*runner.Parts, error) {
		return &runner.Parts{Run: func(ctx context.Context, _ func()) error { return s.run(ctx, rt) }}, nil
	}}
	s.Service = inprocess.New(op, deps)
	return s
}

// newControllerService is a loopbackService for a provisioning controller: it
// runs with a Common completed by a client for the provisioning API.
func newControllerService(name string, builder *APIBuilder, deps inprocess.Deps, waitFor <-chan struct{}, run func(ctx context.Context, common controller.Common) error) *loopbackService {
	return newLoopbackService(name, builder, deps, waitFor, func(ctx context.Context, rt *runner.Runtime) error {
		restConfig, err := rt.Clients.RESTConfig("provisioning_server_url", provisioningapis.GROUP)
		if err != nil {
			return err
		}
		client, err := clientset.NewForConfig(restConfig)
		if err != nil {
			return fmt.Errorf("create provisioning clientset: %w", err)
		}
		return run(ctx, controller.Common{Client: client, Subscriber: rt.Subscriber, Registry: rt.Registerer, Tracer: rt.Tracer})
	})
}
