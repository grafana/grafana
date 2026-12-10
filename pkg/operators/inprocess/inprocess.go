// Package inprocess hosts an operator inside the Grafana server as a
// background service, on the server's loopback apiserver config. It is the
// in-process counterpart of pkg/operators/standalone and, like
// pkg/operators/runner, does not import pkg/server.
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
	"github.com/grafana/grafana/pkg/operators/runner"
	"github.com/grafana/grafana/pkg/setting"
)

// Options are the parts of the Grafana server an in-process operator can run
// without. A nil Tracer is filled by [runner.Run].
type Options struct {
	Tracer tracing.Tracer
	// Subscriber delivers NATS deltas; the server owns its lifecycle. Leave it
	// unset for an operator that must not use NATS.
	Subscriber nats.Subscriber
	// Disabled keeps the service from being started.
	Disabled bool
	// Settings override the operator's Defaults field by field; zero fields
	// keep the default. The [operator] section configures only the standalone
	// binary, so the feature that owns the operator resolves these from its
	// own section.
	Settings runner.Options
}

// Service runs an operator as a registry.BackgroundService.
type Service struct {
	services.NamedService

	op         runner.Operator
	cfg        *setting.Cfg
	registerer prometheus.Registerer
	awaitStart func(ctx context.Context) (*rest.Config, error)
	opts       Options
}

// New hosts op in the Grafana server. awaitStart blocks until op may start and
// returns the loopback config its apiserver clients use. registerer is the
// server's, so the operator's metrics reach its /metrics endpoint.
func New(op runner.Operator, cfg *setting.Cfg, registerer prometheus.Registerer, awaitStart func(ctx context.Context) (*rest.Config, error), opts Options) *Service {
	s := &Service{op: op, cfg: cfg, registerer: registerer, awaitStart: awaitStart, opts: opts}
	s.NamedService = services.NewBasicService(nil, s.running, nil).WithName(op.Name)
	return s
}

// IsDisabled implements registry.CanBeDisabled.
func (s *Service) IsDisabled() bool {
	return s.opts.Disabled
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
	loopback, err := s.awaitStart(ctx)
	if err != nil {
		return err
	}
	rt := &runner.Runtime{
		Cfg:        s.cfg,
		Logger:     logging.FromContext(ctx).With("logger", s.op.LoggerName()),
		Registerer: s.registerer,
		Tracer:     s.opts.Tracer,
		Clients:    runner.NewLoopbackClients(loopback),
		Options:    s.options(),
	}
	if !s.op.NoNATS && nats.Enabled(s.opts.Subscriber) {
		rt.Subscriber = s.opts.Subscriber
	}
	rt.Logger.Info("starting in-process operator", "operator", s.op.Name)
	// The server reports its own readiness; an in-process operator has no
	// health endpoint.
	return runner.Run(ctx, withoutShutdownTimeout(s.op), rt, nil)
}

// withoutShutdownTimeout makes op wait for its controllers when it stops: the
// server may stop the apiserver they use as soon as this service returns.
func withoutShutdownTimeout(op runner.Operator) runner.Operator {
	build := op.Build
	op.Build = func(rt *runner.Runtime) (*runner.Parts, error) {
		parts, err := build(rt)
		if parts != nil {
			parts.ShutdownTimeout = 0
		}
		return parts, err
	}
	return op
}

func (s *Service) options() runner.Options {
	o := s.op.Defaults
	if v := s.opts.Settings.Workers; v > 0 {
		o.Workers = v
	}
	if v := s.opts.Settings.Resync; v > 0 {
		o.Resync = v
	}
	if v := s.opts.Settings.DrainTimeout; v > 0 {
		o.DrainTimeout = v
	}
	return o
}
