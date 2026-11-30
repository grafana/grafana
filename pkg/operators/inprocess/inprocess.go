// Package inprocess hosts an operator inside the Grafana server as a
// background service, on the server's loopback apiserver config. It is the
// in-process counterpart of pkg/operators/runner and, like the operator
// package, does not import pkg/server.
package inprocess

import (
	"context"
	"errors"

	"github.com/grafana/dskit/services"
	"github.com/grafana/grafana-app-sdk/logging"
	"github.com/prometheus/client_golang/prometheus"
	"k8s.io/client-go/rest"

	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/operator"
	"github.com/grafana/grafana/pkg/setting"
)

// Deps is what the Grafana server gives an in-process operator.
type Deps struct {
	Cfg        *setting.Cfg
	Registerer prometheus.Registerer
	Tracer     tracing.Tracer
	// Subscriber delivers NATS deltas; the server owns its lifecycle.
	Subscriber nats.Subscriber
	// Disabled keeps the service from being started.
	Disabled bool
	// Start blocks until the operator may run and returns the loopback config
	// its apiserver clients use.
	Start func(ctx context.Context) (*rest.Config, error)
	// OnStop, when set, is called once the service stops, however it stopped.
	OnStop func()
}

// Service runs an operator as a registry.BackgroundService.
type Service struct {
	services.NamedService

	op   operator.Operator
	deps Deps
}

func New(op operator.Operator, deps Deps) *Service {
	s := &Service{op: op, deps: deps}
	s.NamedService = services.NewBasicService(nil, s.running, s.stopping).WithName(op.Name)
	return s
}

// IsDisabled implements registry.CanBeDisabled.
func (s *Service) IsDisabled() bool {
	return s.deps.Disabled
}

// Run implements registry.BackgroundService.
func (s *Service) Run(ctx context.Context) error {
	if err := s.StartAsync(ctx); err != nil {
		return err
	}
	return s.AwaitTerminated(context.Background())
}

func (s *Service) running(ctx context.Context) error {
	err := s.run(ctx)
	if errors.Is(err, context.Canceled) && ctx.Err() != nil {
		return nil
	}
	return err
}

func (s *Service) run(ctx context.Context) error {
	loopback, err := s.deps.Start(ctx)
	if err != nil {
		return err
	}
	rt := &operator.Runtime{
		Cfg:        s.deps.Cfg,
		Logger:     logging.FromContext(ctx).With("logger", s.op.LoggerName()),
		Registerer: s.deps.Registerer,
		Tracer:     s.deps.Tracer,
		Clients:    operator.NewLoopbackClients(s.deps.Cfg, loopback),
		Options:    s.op.Defaults,
	}
	if !s.op.NoNATS && nats.Enabled(s.deps.Subscriber) {
		rt.Subscriber = s.deps.Subscriber
	}
	rt.Logger.Info("starting in-process operator", "operator", s.op.Name)
	return operator.Run(ctx, s.op, rt, nil)
}

func (s *Service) stopping(error) error {
	if s.deps.OnStop != nil {
		s.deps.OnStop()
	}
	return nil
}
