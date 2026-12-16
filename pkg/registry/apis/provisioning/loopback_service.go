package provisioning

import (
	"context"
	"errors"

	"github.com/grafana/dskit/services"
	"github.com/grafana/grafana-app-sdk/logging"
	clientrest "k8s.io/client-go/rest"
)

// loopbackService is the lifecycle of a provisioning background service that
// is not an operator: it waits until the provisioning API is served and then
// runs on the post-start hook's loopback config until shutdown.
type loopbackService struct {
	services.NamedService

	builder *APIBuilder
	run     func(ctx context.Context, restConfig *clientrest.Config) error
	// onStop, when set, is called once the service stops, however it stopped.
	onStop func()
}

func newLoopbackService(name string, builder *APIBuilder, run func(ctx context.Context, restConfig *clientrest.Config) error) *loopbackService {
	s := &loopbackService{builder: builder, run: run}
	s.NamedService = services.NewBasicService(nil, s.running, s.stopping).WithName(name)
	return s
}

// IsDisabled implements registry.CanBeDisabled.
func (s *loopbackService) IsDisabled() bool {
	return s.builder == nil
}

// Run implements registry.BackgroundService.
func (s *loopbackService) Run(ctx context.Context) error {
	if err := s.StartAsync(ctx); err != nil {
		return err
	}
	return s.AwaitTerminated(context.Background())
}

func (s *loopbackService) running(ctx context.Context) error {
	restConfig, err := s.builder.AwaitLoopbackConfig(ctx)
	if err == nil {
		logging.FromContext(ctx).Info("starting provisioning service", "service", s.ServiceName())
		err = s.run(ctx, restConfig)
	}
	if errors.Is(err, context.Canceled) && ctx.Err() != nil {
		return nil
	}
	return err
}

func (s *loopbackService) stopping(error) error {
	if s.onStop != nil {
		s.onStop()
	}
	return nil
}
